package engine

import (
	"sync"
	"time"

	"bloxfarmbot/internal/model"
)

// Hotkeys polls key state on a goroutine (works while a game has focus) and fires callbacks on key-down edges.
// A binding may require modifier keys (ctrl/alt/shift) to be held; the edge is always on the base key.
type Hotkeys struct {
	mu    sync.Mutex
	state func(vk int) bool
	poll  time.Duration
	binds map[model.Combo]*binding
	stop  chan struct{}
}

type binding struct {
	combo   model.Combo
	cb      func()
	keyDown bool
}

func NewHotkeys(state func(vk int) bool, poll time.Duration) *Hotkeys {
	return &Hotkeys{state: state, poll: poll, binds: map[model.Combo]*binding{}}
}

// Bind registers cb for vk with no modifiers. A key already held at bind time must not fire.
func (h *Hotkeys) Bind(vk int, cb func()) {
	h.BindCombo(model.Combo{VK: vk}, cb)
}

// BindCombo registers cb for a modifier combo, keyed by the whole combo (base VK + modifiers) so combos that
// share a base key (e.g. ctrl+1 and alt+1) can coexist.
// A base key already held at bind time must not fire.
func (h *Hotkeys) BindCombo(c model.Combo, cb func()) {
	h.mu.Lock()
	h.binds[c] = &binding{combo: c, cb: cb, keyDown: h.state(c.VK)}
	h.mu.Unlock()
}

func (h *Hotkeys) Clear() {
	h.mu.Lock()
	h.binds = map[model.Combo]*binding{}
	h.mu.Unlock()
}

// PollOnce checks every binding once (exposed for tests).
// A combo fires on the base key's down edge only, when all its modifiers are held.
func (h *Hotkeys) PollOnce() {
	h.mu.Lock()
	var fire []func()
	for _, b := range h.binds {
		c := b.combo
		keyNow := h.state(c.VK)
		mods := (!c.Ctrl || h.state(0x11)) && (!c.Alt || h.state(0x12)) && (!c.Shift || h.state(0x10))
		if keyNow && !b.keyDown && mods {
			fire = append(fire, b.cb)
		}
		b.keyDown = keyNow
	}
	h.mu.Unlock()
	for _, cb := range fire { // outside the lock: callbacks may rebind
		func() {
			defer func() { _ = recover() }()
			cb()
		}()
	}
}

func (h *Hotkeys) Start() {
	h.mu.Lock()
	if h.stop != nil {
		h.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	h.stop = stop
	h.mu.Unlock()
	go func() {
		t := time.NewTicker(h.poll)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				h.PollOnce()
			}
		}
	}()
}

func (h *Hotkeys) Stop() {
	h.mu.Lock()
	if h.stop != nil {
		close(h.stop)
		h.stop = nil
	}
	h.mu.Unlock()
}
