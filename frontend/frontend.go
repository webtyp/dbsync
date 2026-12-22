// Package frontend is dbsync's browser side: the tab lock and the storage request ClientConfig needs in a browser.
package frontend

import "webtyp.com/js"

type frontendError string

func (e frontendError) Error() string { return string(e) }

const (
	errNoWebLocks       frontendError = "dbsync: this browser has no Web Locks (navigator.locks)"
	errNoStorageManager frontendError = "dbsync: this browser has no storage manager (navigator.storage)"
)

// TabLock holds a Web Lock for the page's whole life, so a second tab of the same profile cannot open the local
// database (ClientConfig.Lock).
type TabLock struct{}

// TryLock blocks until the browser answers: never call it from a JavaScript event callback.
func (TabLock) TryLock(name string) (bool, error) {
	locks := js.Global().Get("navigator").Get("locks")
	if locks.IsUndefined() || locks.IsNull() {
		return false, errNoWebLocks
	}
	got := make(chan bool, 1) // buffered: the JS callback must never block
	opts := js.Global().Get("Object").New()
	opts.Set("ifAvailable", true)
	var cb js.Func
	cb = js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) == 0 || args[0].IsNull() || args[0].IsUndefined() {
			got <- false
			return nil
		}
		got <- true
		// A promise that never resolves keeps the lock until the page closes.
		return js.Global().Get("Promise").New(js.FuncOf(func(js.Value, []js.Value) any { return nil }))
	})
	locks.Call("request", name, opts, cb)
	return <-got, nil
}

// Persister asks navigator.storage.persist() (ClientConfig.Persister): Chrome and Edge grant it to an installed app
// (PWA) and to a site the person uses often, and then never delete its data to free disk.
type Persister struct{}

// Persist blocks until the browser answers: never call it from a JavaScript event callback.
func (Persister) Persist() (bool, error) {
	storage := js.Global().Get("navigator").Get("storage")
	if storage.IsUndefined() || storage.IsNull() {
		return false, errNoStorageManager
	}
	got := make(chan bool, 1) // buffered: the JS callback must never block
	var then, fail js.Func
	then = js.FuncOf(func(_ js.Value, args []js.Value) any {
		got <- len(args) > 0 && args[0].Truthy()
		then.Release()
		fail.Release()
		return nil
	})
	fail = js.FuncOf(func(js.Value, []js.Value) any {
		got <- false
		then.Release()
		fail.Release()
		return nil
	})
	storage.Call("persist").Call("then", then, fail)
	return <-got, nil
}
