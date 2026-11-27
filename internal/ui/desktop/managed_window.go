package desktop

// managedWindow is the lifecycle state shared by the tool, editor and settings
// windows: the native handle, a generation counter, a creation-pending flag, a
// render-scope flag and a one-shot focus request. Callbacks capture the
// sequence they were created under and ignore themselves once it has moved, so
// a delayed close or creation can never touch a replacement window.
//
// What each window does around these primitives (which app state it needs, how
// it closes, what it shows) stays with the window itself.
type managedWindow struct {
	handle toolsWindow
	// sequence is bumped when a creation starts and again on every release.
	sequence uint64
	// pending is set from the moment creation is requested until the deferred
	// create callback has accepted it.
	pending bool
	// rendering is true while this window's own view callback is running.
	rendering bool
	// focusRequested asks the next frame of the window to take keyboard focus.
	focusRequested bool
}

// windowSpawn describes one deferred window creation.
type windowSpawn struct {
	// sequence is the generation returned by begin.
	sequence uint64
	// wanted reports whether the app state still asks for this window, in
	// addition to the generation check.
	wanted func() bool
	// build runs the window factory.
	build func() toolsWindow
	// attached is optional and runs once the handle is stored, before the
	// window is shown.
	attached func(toolsWindow)
	// failed runs when the factory returned no window and reports whether the
	// other windows should be invalidated afterwards.
	failed func() bool
}

func (m *managedWindow) isCurrent(sequence uint64) bool { return m.sequence == sequence }

// focused reports whether the window is being rendered or holds native focus.
func (m *managedWindow) focused() bool {
	return m.rendering || m.handle != nil && m.handle.IsFocused()
}

func (m *managedWindow) invalidate() {
	if m.handle != nil {
		m.handle.Invalidate()
	}
}

func (m *managedWindow) setTitle(title string) {
	if m.handle != nil {
		m.handle.SetTitle(title)
	}
}

// begin starts a creation. It refuses while another creation is pending.
func (m *managedWindow) begin() (uint64, bool) {
	if m.pending {
		return 0, false
	}
	m.sequence++
	m.pending = true
	return m.sequence, true
}

// enterRender marks the window as rendering and returns the function that
// restores the previous value, so nested render scopes stay correct.
func (m *managedWindow) enterRender() (restore func()) {
	previous := m.rendering
	m.rendering = true
	return func() { m.rendering = previous }
}

// release detaches the handle and invalidates every callback created under an
// earlier sequence. The caller destroys the returned window, if any.
func (m *managedWindow) release() toolsWindow {
	w := m.handle
	m.handle = nil
	m.pending = false
	m.focusRequested = false
	m.sequence++
	return w
}

// destroyWindow hides w and destroys it after the current frame. A dock button
// can run inside the window's own render callback, so its surface must not be
// destroyed underneath the UI engine.
func destroyWindow(w toolsWindow) {
	if w != nil {
		w.Hide()
		w.Update(w.Close)
	}
}

// spawnWindow runs the creation in s. Native window creation can dispatch
// nested platform events, so it is deferred until the current rendering
// callback has returned, as for close. Without a native application or
// dispatcher (an injected headless factory) it runs immediately: no OS calls
// or event loop are involved.
func (a *app) spawnWindow(m *managedWindow, s windowSpawn) {
	create := func() {
		current := func() bool { return m.isCurrent(s.sequence) && s.wanted() }
		if !current() {
			return
		}
		m.pending = false
		w := s.build()
		if !current() {
			destroyWindow(w)
			return
		}
		if w == nil {
			if !s.failed() {
				return
			}
		} else {
			m.handle = w
			if s.attached != nil {
				s.attached(w)
			}
			a.showPresenceWindow(w)
		}
		a.invalidateWindows()
	}
	if a.win != nil || a.dispatch != nil {
		a.postUI(create)
	} else {
		create()
	}
}
