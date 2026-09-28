# 0006. The watcher's events channel is never closed, to avoid a send-on-closed-channel panic race

## Status
Accepted

## Context
`Watcher.schedule` sends debounced events into `w.events` from a `time.AfterFunc` callback that
can fire concurrently with `Run`'s own shutdown. In Go, a `select` with a send case on a closed
channel is not a "not ready" case that gets skipped — it panics, regardless of what else in the
`select` is ready. So if `Run`'s shutdown goroutine closed `w.events` while a debounce timer's
callback was still trying to send to it, that send would panic.

## Decision
`Run`'s shutdown goroutine closes a separate `done chan struct{}` instead of `w.events`.
`schedule`'s callback selects on `w.events <- Event{...}` and `<-w.done` — once `done` is closed,
every pending callback's send attempt takes the `done` case instead of blocking or panicking.
`Events()` is therefore never closed; callers detect shutdown by selecting on their own `ctx`
(as `daemon.runWatch` does), not by relying on channel closure.

## Consequences
- Don't "simplify" this by closing `w.events` directly in `Run` — that reintroduces the exact
  panic race this design avoids.
- Any new producer that sends into `w.events` must follow the same `select` pattern against
  `done`, not send unconditionally.

## References
- `internal/watcher/watcher.go` (`done`, `Events`, `Run`, `schedule`)
