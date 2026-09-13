package syncengine

// FullSync performs a complete reconciliation pass over the whole
// directory tree (FR-006). It is deliberately just Scan(): the first
// sync after two devices pair isn't a special case — an empty index
// naturally makes every discovered file "new" and therefore a transfer,
// which is exactly a full initial mirror. The same function also serves
// on-demand (`syncgo sync`, T033) and periodic (poll-trigger, T056)
// full passes.
func (e *Engine) FullSync() (transfers []string, deletes []string, renames []RenamePair, err error) {
	return e.Scan()
}
