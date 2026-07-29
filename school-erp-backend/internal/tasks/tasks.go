// Package tasks holds the task-type constants and payloads shared between the
// api (which enqueues) and the worker (which handles). Both import this rather
// than each other, so a renamed task breaks the build instead of silently
// filling the dead-letter queue.
package tasks

import "github.com/google/uuid"

const (
	// Maintenance — fanned out over every tenant on a schedule, no payload.
	TypePartitionsEnsure = "maintenance:partitions.ensure"

	// Attendance.
	TypeAbsenceAlerts = "attendance:absence.alerts"

	// Notices and notifications land here in the next R2 slice.
	TypeNoticePublish = "notice:publish"
	// TypeNotifySend drains one school's outbox. Enqueued by the api right after
	// a publish commits, so a notice goes out in seconds rather than waiting for
	// the tick.
	TypeNotifySend = "notify:send"
	// TypeNotifyTick does the same across every school on a schedule. It is the
	// safety net: scheduled notices whose time has come, and anything a crashed
	// worker left pending, both need a trigger that no request will ever send.
	TypeNotifyTick = "notify:tick"
)

// AbsenceAlertsPayload asks the worker to notify guardians of every student
// marked absent on a date, for one branch. Branch rather than whole-school so a
// chain's campuses can have different cut-off times.
type AbsenceAlertsPayload struct {
	BranchID uuid.UUID `json:"branch_id"`
	Date     string    `json:"date"` // YYYY-MM-DD
}
