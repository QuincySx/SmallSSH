import Foundation
import CryptoKit
import Security
import LocalAuthentication

struct Input: Decodable {
    let action: String; var key: Data?; let blob: Data?; let reason: String?
    mutating func wipeSecrets() { if key != nil { wipe(&key!) } }
}
struct Envelope: Codable { let version: Int; let privateKey: Data; let ephemeral: Data; let ciphertext: Data }
struct Output: Encodable {
    var supported: Bool?; var touchID: Bool?; var blob: Data?; var key: Data?; var error: String?
    mutating func wipeSecrets() { if key != nil { wipe(&key!) } }
}
let domain = Data("ssh-workbench/device-unlock/v1".utf8)
let maxMessage = 65536

/// memset_s may not be optimized away, unlike a plain store loop.
func wipe(_ pointer: UnsafeMutableRawPointer, _ count: Int) { _ = memset_s(pointer, count, 0, count) }
func wipe(_ data: inout Data) {
    data.withUnsafeMutableBytes { bytes in if let base = bytes.baseAddress { wipe(base, bytes.count) } }
}

func handle(_ input: Input) throws -> Output {
    let context = LAContext()
    context.touchIDAuthenticationAllowableReuseDuration = 0
    context.localizedReason = input.reason ?? "解锁 SmallSSH"
    defer { context.invalidate() }
    guard SecureEnclave.isAvailable else { throw NSError(domain:"设备未提供 Secure Enclave",code:1) }
    var availabilityError: NSError?
    guard context.canEvaluatePolicy(.deviceOwnerAuthentication, error: &availabilityError) else {
        throw availabilityError ?? NSError(domain:"请先设置系统登录认证",code:2)
    }
    if input.action == "probe" {
        let biometricsAvailable = context.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: nil)
        return Output(supported:true, touchID:biometricsAvailable && context.biometryType == .touchID)
    }
    if input.action == "wrap" {
        guard let data = input.key, data.count == 32 else { throw NSError(domain:"密钥长度无效",code:3) }
        var error: Unmanaged<CFError>?
        guard let control = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
                    [.privateKeyUsage, .userPresence], &error) else {
            throw error!.takeRetainedValue() as Error
        }
        let protected = try SecureEnclave.P256.KeyAgreement.PrivateKey(accessControl:control)
        let ephemeral = P256.KeyAgreement.PrivateKey()
        let shared = try ephemeral.sharedSecretFromKeyAgreement(with:protected.publicKey)
        let key = shared.hkdfDerivedSymmetricKey(using:SHA256.self,salt:domain,sharedInfo:domain,outputByteCount:32)
        let box = try AES.GCM.seal(data,using:key,authenticating:domain)
        let envelope = Envelope(version:1,privateKey:protected.dataRepresentation,ephemeral:ephemeral.publicKey.x963Representation,ciphertext:box.combined!)
        return Output(blob:try JSONEncoder().encode(envelope))
    }
    if input.action == "unwrap" {
        guard let blob = input.blob else { throw NSError(domain:"缺少设备密钥",code:4) }
        let envelope = try JSONDecoder().decode(Envelope.self,from:blob)
        guard envelope.version == 1 else { throw NSError(domain:"版本不支持",code:5) }
        let protected = try SecureEnclave.P256.KeyAgreement.PrivateKey(dataRepresentation:envelope.privateKey,authenticationContext:context)
        let publicKey = try P256.KeyAgreement.PublicKey(x963Representation:envelope.ephemeral)
        let shared = try protected.sharedSecretFromKeyAgreement(with:publicKey)
        let key = shared.hkdfDerivedSymmetricKey(using:SHA256.self,salt:domain,sharedInfo:domain,outputByteCount:32)
        let data = try AES.GCM.open(AES.GCM.SealedBox(combined:envelope.ciphertext),using:key,authenticating:domain)
        return Output(key:data)
    }
    throw NSError(domain:"不支持的认证操作",code:6)
}

/// Reads the request into one fixed buffer and fails as soon as it passes the
/// limit, instead of reading an unbounded stream to its end first.
func readRequest(into buffer: UnsafeMutableRawBufferPointer) throws -> Int {
    var count = 0
    while true {
        var n: Int
        if count == buffer.count {
            var probe: UInt8 = 0
            n = read(STDIN_FILENO, &probe, 1)
            probe = 0
            if n > 0 { throw NSError(domain:"请求过大",code:7) }
        } else {
            n = read(STDIN_FILENO, buffer.baseAddress! + count, buffer.count - count)
        }
        if n < 0 {
            if errno == EINTR { continue }
            throw NSError(domain:"读取请求失败",code:8)
        }
        if n == 0 { return count }
        count += n
    }
}

func respond(_ output: Output) throws {
    var encoded = try JSONEncoder().encode(output)
    defer { wipe(&encoded) }
    guard encoded.count <= maxMessage else { throw NSError(domain:"响应过大",code:9) }
    FileHandle.standardOutput.write(encoded)
}

func run() -> Int32 {
    let request = UnsafeMutableRawBufferPointer.allocate(byteCount: maxMessage, alignment: 1)
    defer { wipe(request.baseAddress!, request.count); request.deallocate() }
    do {
        let count = try readRequest(into: request)
        var input = try JSONDecoder().decode(Input.self, from: Data(bytesNoCopy: request.baseAddress!, count: count, deallocator: .none))
        defer { input.wipeSecrets() }
        var output = try handle(input)
        defer { output.wipeSecrets() }
        try respond(output)
        return 0
    } catch {
        try? respond(Output(error:"系统认证未完成：\(error.localizedDescription)"))
        return 1
    }
}
exit(run())
