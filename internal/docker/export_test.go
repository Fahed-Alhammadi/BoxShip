package docker

import "time"

// SetStopSettle shortens the wait after a failed stop; call the result to
// put it back.
func SetStopSettle(margin, max, poll time.Duration) (restore func()) {
	a, b, c := stopSettleMargin, stopSettleMax, stopSettlePoll
	stopSettleMargin, stopSettleMax, stopSettlePoll = margin, max, poll
	return func() { stopSettleMargin, stopSettleMax, stopSettlePoll = a, b, c }
}

// SetUnseenHelperWaits replaces the pauses of removeUnseenHelper.
func SetUnseenHelperWaits(w []time.Duration) (restore func()) {
	old := unseenHelperWaits
	unseenHelperWaits = w
	return func() { unseenHelperWaits = old }
}
