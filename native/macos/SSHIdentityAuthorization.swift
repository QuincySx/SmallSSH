import AppKit
import CryptoKit
import Darwin
import Foundation
import LocalAuthentication

// Deadlines use monotonic time that keeps counting while the Mac sleeps:
// CLOCK_MONOTONIC_RAW advances during sleep, whereas DispatchTime
// (CLOCK_UPTIME_RAW) pauses and would extend every lease by the time asleep.
// Wall time is display metadata only.
func sshIdentityMonotonicNow() -> UInt64 { clock_gettime_nsec_np(CLOCK_MONOTONIC_RAW) }

struct SSHIdentityAuthorization {
    struct Lease {
        let id: String
        let key: String
        let start: UInt64
        let expiration: UInt64
        var lastUsed: UInt64
        var idleSeconds: Int
        let wallStart: Int64
        func valid(_ now: UInt64) -> Bool {
            now < expiration && (idleSeconds == 0 || now < lastUsed + UInt64(idleSeconds)*1_000_000_000)
        }
        func milliseconds(_ tick: UInt64) -> Int64 { wallStart + Int64((tick-start)/1_000_000) }
        var publicInfo: [String: Any] {
            ["id": id, "key": key, "started": wallStart, "expires": milliseconds(expiration), "lastUsed": milliseconds(lastUsed), "idleSeconds": idleSeconds]
        }
    }
    enum Scope { case requests(Set<UInt64>); case until(Lease) }
    private var scopes: [String: Scope] = [:]
    static let durations = [60, 300, 3600, 86400]
    mutating func allow(key: String, requests: Set<UInt64>) { scopes[key] = .requests(requests) }
    mutating func allow(key: String, seconds: Int, now: UInt64, wall: Int64 = 0) -> Bool {
        guard Self.durations.contains(seconds) else { return false }
        scopes[key] = .until(Lease(id: UUID().uuidString, key: key, start: now, expiration: now+UInt64(seconds)*1_000_000_000, lastUsed: now, idleSeconds: 900, wallStart: wall))
        return true
    }
    func allows(key: String, request: UInt64, now: UInt64) -> Bool {
        switch scopes[key] {
        case .requests(let ids): return ids.contains(request)
        case .until(let lease): return lease.valid(now)
        case nil: return false
        }
    }
    func has(key: String) -> Bool { scopes[key] != nil }
    func mode(key: String) -> String { if case .until = scopes[key] { return "lease" }; return "verified" }
    func leases(now: UInt64) -> [Lease] {
        scopes.values.compactMap { if case .until(let lease) = $0, lease.valid(now) { return lease }; return nil }.sorted { $0.key < $1.key }
    }
    mutating func expired(now: UInt64) -> [Lease] {
        let expired = scopes.values.compactMap { scope -> Lease? in if case .until(let lease) = scope, !lease.valid(now) { return lease }; return nil }
        for lease in expired { scopes.removeValue(forKey: lease.key) }
        return expired
    }
    mutating func adjust(key: String, id: String, idle: Int, now: UInt64) -> Lease? {
        guard idle == 0 || (60...1800).contains(idle), case .until(var lease) = scopes[key], lease.id == id, lease.valid(now) else { return nil }
        let previous = lease; lease.idleSeconds = idle; scopes[key] = .until(lease); return previous
    }
    mutating func revoke(key: String, id: String, now: UInt64) -> Lease? {
        guard case .until(let lease) = scopes[key], lease.id == id, lease.valid(now) else { return nil }
        scopes.removeValue(forKey: key); return lease
    }
    mutating func consume(key: String, request: UInt64, now: UInt64 = 0) {
        switch scopes[key] {
        case .requests(var ids):
            ids.remove(request); if ids.isEmpty { scopes.removeValue(forKey: key) } else { scopes[key] = .requests(ids) }
        case .until(var lease): lease.lastUsed = now; scopes[key] = .until(lease)
        case nil: break
        }
    }
    // A request that ends without a signature leaves a lease untouched.
    mutating func discard(key: String, request: UInt64) {
        if case .requests = scopes[key] { consume(key: key, request: request) }
    }
    mutating func remove(key: String) { scopes.removeValue(forKey: key) }
    mutating func clear() { scopes.removeAll() }
}

// LAContext in production; QA substitutes a recorder.
protocol SSHIdentityAuthenticationContext: AnyObject { func invalidate() }
extension LAContext: SSHIdentityAuthenticationContext {}

// Grants and the authenticated contexts behind them. A context is kept only
// while its key still has an unconsumed, unexpired scope.
struct SSHIdentityAuthorizationState {
    private(set) var grants = SSHIdentityAuthorization()
    private var contexts: [String: SSHIdentityAuthenticationContext] = [:]
    private let clock: () -> UInt64
    init(clock: @escaping () -> UInt64 = sshIdentityMonotonicNow) { self.clock = clock }
    var now: UInt64 { clock() }
    var contextCount: Int { contexts.count }
    func context(_ key: String) -> SSHIdentityAuthenticationContext? { contexts[key] }
    func allows(key: String, request: UInt64) -> Bool { grants.allows(key: key, request: request, now: now) }
    func mode(key: String) -> String { grants.mode(key: key) }
    func leases() -> [SSHIdentityAuthorization.Lease] { grants.leases(now: now) }
    mutating func allow(key: String, requests: Set<UInt64>, context: SSHIdentityAuthenticationContext) {
        grants.allow(key: key, requests: requests); store(context, for: key)
    }
    mutating func allow(key: String, seconds: Int, wall: Int64, context: SSHIdentityAuthenticationContext) -> SSHIdentityAuthorization.Lease? {
        guard grants.allow(key: key, seconds: seconds, now: now, wall: wall) else { return nil }
        store(context, for: key)
        return grants.leases(now: now).first { $0.key == key }
    }
    mutating func consume(key: String, request: UInt64) { grants.consume(key: key, request: request, now: now); releaseUnused(key) }
    mutating func discard(key: String, request: UInt64) { grants.discard(key: key, request: request); releaseUnused(key) }
    mutating func adjust(key: String, id: String, idle: Int) -> SSHIdentityAuthorization.Lease? { grants.adjust(key: key, id: id, idle: idle, now: now) }
    mutating func revoke(key: String, id: String) -> SSHIdentityAuthorization.Lease? {
        guard let lease = grants.revoke(key: key, id: id, now: now) else { return nil }
        drop(key); return lease
    }
    mutating func expire() -> [SSHIdentityAuthorization.Lease] {
        let expired = grants.expired(now: now)
        for lease in expired { drop(lease.key) }
        return expired
    }
    // Returns the still-valid lease so the caller can audit its revocation.
    mutating func remove(key: String) -> [SSHIdentityAuthorization.Lease] {
        let active = leases().filter { $0.key == key }
        grants.remove(key: key); drop(key); return active
    }
    // Sleep, screen lock and owner lock all end every reusable authorization.
    mutating func revokeAll() -> [SSHIdentityAuthorization.Lease] {
        let active = leases()
        grants.clear(); contexts.values.forEach { $0.invalidate() }; contexts.removeAll()
        return active
    }
    private mutating func store(_ context: SSHIdentityAuthenticationContext, for key: String) {
        if let previous = contexts[key], previous !== context { previous.invalidate() }
        contexts[key] = context
    }
    private mutating func drop(_ key: String) { contexts.removeValue(forKey: key)?.invalidate() }
    private mutating func releaseUnused(_ key: String) { if !grants.has(key: key) { drop(key) } }
}

// Batches may only join requests from one kernel-verified caller instance
// (audit_token_t, checked by the Go agent). A bare PID can be recycled, so
// requests without that identity are never grouped. Fields are length-prefixed
// so no text inside one field can impersonate another.
func sshIdentitySigningGroup(request: UInt64, key: String, processInstance: String, executableID: String, appID: String, batch: String) -> String {
    guard !batch.isEmpty, !processInstance.isEmpty, !executableID.isEmpty else { return "request:\(request)" }
    return "batch:" + [key, processInstance, executableID, appID, batch].map { "\($0.utf8.count):\($0)" }.joined()
}

// A cached authentication that can no longer sign silently surfaces as one of
// these statuses; the caller must ask the owner again instead of prompting.
func sshIdentityRequiresInteraction(_ error: Error) -> Bool {
    let statuses: Set<Int> = [Int(errSecInteractionNotAllowed), Int(errSecAuthFailed)]
    if case CryptoKitError.underlyingCoreCryptoError(let status) = error { return statuses.contains(Int(status)) }
    let error = error as NSError
    if error.domain == NSOSStatusErrorDomain && statuses.contains(error.code) { return true }
    if error.domain == LAError.errorDomain, let code = LAError.Code(rawValue: error.code),
       [.notInteractive, .invalidContext, .authenticationFailed].contains(code) { return true }
    if let underlying = error.userInfo[NSUnderlyingErrorKey] as? Error { return sshIdentityRequiresInteraction(underlying) }
    return false
}

// Registered on the main queue by the agent. QA passes private centers and a
// nil queue so delivery is synchronous and nothing is broadcast system-wide.
final class SSHIdentitySystemLockObserver {
    static let screenLocked = Notification.Name("com.apple.screenIsLocked")
    private var observers: [(NotificationCenter, NSObjectProtocol)] = []
    init(workspace: NotificationCenter, distributed: NotificationCenter, queue: OperationQueue?, handler: @escaping () -> Void) {
        for name in [NSWorkspace.willSleepNotification, NSWorkspace.screensDidSleepNotification] {
            observers.append((workspace, workspace.addObserver(forName: name, object: nil, queue: queue) { _ in handler() }))
        }
        observers.append((distributed, distributed.addObserver(forName: Self.screenLocked, object: nil, queue: queue) { _ in handler() }))
    }
    deinit { for (center, observer) in observers { center.removeObserver(observer) } }
}

#if IDENTITY_QA
private final class QAContext: SSHIdentityAuthenticationContext {
    private(set) var invalidated = false
    func invalidate() { invalidated = true }
}

func sshIdentitySelfTest() {
    var grants = SSHIdentityAuthorization()
    let now: UInt64 = 100_000_000_000
    precondition(!grants.allows(key: "a", request: 1, now: now))
    grants.allow(key: "a", requests: [1, 2])
    precondition(grants.allows(key: "a", request: 1, now: now))
    precondition(!grants.allows(key: "b", request: 1, now: now))
    grants.consume(key: "a", request: 1)
    precondition(!grants.allows(key: "a", request: 1, now: now))
    precondition(grants.allows(key: "a", request: 2, now: now))
    grants.consume(key: "a", request: 2)
    for seconds in SSHIdentityAuthorization.durations {
        precondition(grants.allow(key: "a", seconds: seconds, now: now))
        let lease = grants.leases(now: now)[0]
        precondition(grants.adjust(key: "a", id: lease.id, idle: 0, now: now) != nil)
        precondition(grants.allows(key: "a", request: 999, now: now+UInt64(seconds)*1_000_000_000-1))
        precondition(!grants.allows(key: "a", request: 999, now: now+UInt64(seconds)*1_000_000_000))
    }
    precondition(grants.allow(key: "a", seconds: 3600, now: now, wall: 123000))
    let lease = grants.leases(now: now)[0]
    precondition(lease.publicInfo["started"] as? Int64 == 123000)
    precondition(grants.adjust(key: "a", id: "stale", idle: 0, now: now) == nil)
    grants.consume(key: "a", request: 9, now: now+600_000_000_000)
    precondition(grants.allows(key: "a", request: 10, now: now+1499_000_000_000))
    precondition(!grants.allows(key: "a", request: 10, now: now+1500_000_000_000))
    precondition(grants.expired(now: now+1500_000_000_000).count == 1)
    precondition(grants.adjust(key: "a", id: lease.id, idle: 0, now: now+1500_000_000_000) == nil)
    precondition(!grants.allow(key: "b", seconds: 59, now: now))
    grants.clear()
    sshIdentitySleepClockQA()
    sshIdentitySystemLockQA()
    sshIdentityContextLifetimeQA()
    sshIdentityProcessGroupQA()
    print("SSH identity authorization QA passed; no keychain, notifications or authentication UI accessed")
}

// (a) Time spent asleep counts against duration and idle limits.
private func sshIdentitySleepClockQA() {
    let uptime = clock_gettime_nsec_np(CLOCK_UPTIME_RAW)
    precondition(sshIdentityMonotonicNow() >= uptime, "lease clock must include sleep")
    var tick: UInt64 = 50_000_000_000
    var state = SSHIdentityAuthorizationState(clock: { tick })
    let duration = QAContext()
    precondition(state.allow(key: "duration", seconds: 60, wall: 0, context: duration) != nil)
    tick += 59_000_000_000
    precondition(state.allows(key: "duration", request: 1) && state.expire().isEmpty)
    tick += 2_000_000_000
    let expired = state.expire()
    precondition(expired.map(\.key) == ["duration"] && duration.invalidated && state.context("duration") == nil)
    precondition(!state.allows(key: "duration", request: 1))

    let idle = QAContext()
    let started = tick
    precondition(state.allow(key: "idle", seconds: 3600, wall: 0, context: idle) != nil)
    state.consume(key: "idle", request: 1)
    precondition(!idle.invalidated && state.context("idle") === idle)
    tick = started + 901_000_000_000
    precondition(!state.allows(key: "idle", request: 2))
    precondition(state.expire().map(\.key) == ["idle"] && idle.invalidated && state.contextCount == 0)
}

// (b) Sleep, display sleep and screen lock revoke every lease and context.
private func sshIdentitySystemLockQA() {
    let workspace = NotificationCenter(), distributed = NotificationCenter()
    var state = SSHIdentityAuthorizationState(clock: { 10_000_000_000 })
    var revoked: [[String]] = []
    let observer = SSHIdentitySystemLockObserver(workspace: workspace, distributed: distributed, queue: nil) {
        revoked.append(state.revokeAll().map(\.key))
    }
    for (center, name) in [(workspace, NSWorkspace.willSleepNotification), (workspace, NSWorkspace.screensDidSleepNotification), (distributed, SSHIdentitySystemLockObserver.screenLocked)] {
        let lease = QAContext(), single = QAContext()
        precondition(state.allow(key: "lease", seconds: 3600, wall: 0, context: lease) != nil)
        state.allow(key: "single", requests: [7], context: single)
        precondition(state.contextCount == 2)
        center.post(name: name, object: nil)
        precondition(revoked.last == ["lease"], "\(name.rawValue) did not revoke the lease")
        precondition(lease.invalidated && single.invalidated && state.contextCount == 0)
        precondition(!state.allows(key: "lease", request: 1) && !state.allows(key: "single", request: 7) && state.leases().isEmpty)
    }
    precondition(revoked.count == 3)
    withExtendedLifetime(observer) {}
}

// (c) Single-use and batch contexts end with their last request; replacing a
// context invalidates the previous one.
private func sshIdentityContextLifetimeQA() {
    var state = SSHIdentityAuthorizationState(clock: { 1 })
    let single = QAContext()
    state.allow(key: "k", requests: [1], context: single)
    precondition(state.context("k") === single)
    state.consume(key: "k", request: 1)
    precondition(single.invalidated && state.context("k") == nil && !state.grants.has(key: "k"))

    let batch = QAContext()
    state.allow(key: "k", requests: [2, 3], context: batch)
    state.consume(key: "k", request: 2)
    precondition(!batch.invalidated && state.context("k") === batch)
    state.discard(key: "k", request: 3)
    precondition(batch.invalidated && state.context("k") == nil)

    let first = QAContext(), second = QAContext()
    state.allow(key: "k", requests: [4], context: first)
    state.allow(key: "k", requests: [5], context: second)
    precondition(first.invalidated && !second.invalidated && state.contextCount == 1)
    precondition(state.allow(key: "k", seconds: 300, wall: 0, context: second) != nil && !second.invalidated)
    state.discard(key: "k", request: 99)
    precondition(!second.invalidated && state.context("k") === second, "a cancelled request must not end a lease")
    precondition(state.remove(key: "k").count == 1 && second.invalidated && state.contextCount == 0)

    precondition(sshIdentityRequiresInteraction(NSError(domain: NSOSStatusErrorDomain, code: Int(errSecInteractionNotAllowed))))
    precondition(sshIdentityRequiresInteraction(CryptoKitError.underlyingCoreCryptoError(error: errSecInteractionNotAllowed)))
    precondition(sshIdentityRequiresInteraction(NSError(domain: "wrapper", code: 1, userInfo: [NSUnderlyingErrorKey: NSError(domain: LAError.errorDomain, code: LAError.Code.notInteractive.rawValue)])))
    precondition(!sshIdentityRequiresInteraction(NSError(domain: NSOSStatusErrorDomain, code: Int(errSecParam))))
}

// (d) A recycled PID with another verified instance never joins a batch.
private func sshIdentityProcessGroupQA() {
    let first = sshIdentitySigningGroup(request: 1, key: "k", processInstance: "darwin-audit:a", executableID: "image", appID: "", batch: "connection:6:tester")
    let pipelined = sshIdentitySigningGroup(request: 2, key: "k", processInstance: "darwin-audit:a", executableID: "image", appID: "", batch: "connection:6:tester")
    let recycled = sshIdentitySigningGroup(request: 3, key: "k", processInstance: "darwin-audit:b", executableID: "image", appID: "", batch: "connection:6:tester")
    precondition(first == pipelined && first != recycled)
    precondition(sshIdentitySigningGroup(request: 4, key: "k", processInstance: "", executableID: "image", appID: "", batch: "b") == "request:4")
    precondition(sshIdentitySigningGroup(request: 5, key: "k", processInstance: "i", executableID: "", appID: "", batch: "b") == "request:5")
    precondition(sshIdentitySigningGroup(request: 6, key: "k", processInstance: "i", executableID: "e", appID: "", batch: "") == "request:6")
    let split = sshIdentitySigningGroup(request: 7, key: "k", processInstance: "a\0b", executableID: "c", appID: "", batch: "d")
    let shifted = sshIdentitySigningGroup(request: 8, key: "k", processInstance: "a", executableID: "b\0c", appID: "", batch: "d")
    precondition(split != shifted)
}
#endif
