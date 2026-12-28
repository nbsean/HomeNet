// SPDX-License-Identifier: GPL-3.0-or-later
package runtime

// Each slot belongs to a single validated path in FlowWatch.Paths. Keep
// the source failure time, first worker time and second source time. These
// are observations, not a probe queue. No volatile IDs leave the worker.
type evidence [3]int64

func (e evidence) pending(now int64) bool {
	return e[0] > 0 && e[0] <= e[1] && e[2] == 0 && now-e[1] >= 8 && now-e[0] <= 45
}

// Use a fresh same-target observation by the core for the second round.
// Never issue another request within the line's ordinary quiet period.
func (e *evidence) record(now, failure int64, result string) {
	if result == "checked" || failure < 0 {
		*e = evidence{}
		return
	}
	if failure <= 0 || failure > now || now-failure > 30 || result != "failed" && result != "timeout" {
		return
	}
	if e[0] == 0 {
		*e = evidence{failure, now, 0}
	} else if e.pending(now) && failure > e[1] && failure-e[0] >= 8 {
		e[2] = failure
	}
}

func (s FlowSample) Confirmed(now int64) bool {
	e := s.Window
	return e[0] > 0 && e[0] <= e[1] && e[2] > e[1] && e[2]-e[0] >= 8 &&
		e[2] <= s.At && s.At <= now && now-e[0] <= 45 && (s.Signal == "failed" || s.Signal == "timeout")
}

// One ordinary live check and one independent second round can share
// a worker, but a shared pool must never consume both slots.
type evidenceRound [2]string

func (r *evidenceRound) take(pool string) bool {
	if pool == "" || r[0] == pool || r[1] != "" {
		return false
	}
	if r[0] == "" {
		r[0] = pool
	} else {
		r[1] = pool
	}
	return true
}
