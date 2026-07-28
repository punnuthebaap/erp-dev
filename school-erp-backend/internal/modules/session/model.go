// Package session manages academic sessions (2026-27, 2027-28, ...).
//
// Everything dated in the product resolves through a session: attendance, fee
// cycles, exams, enrolments. Exactly one session is active at a time, enforced by
// a partial unique index — two actives would silently split a school's data.
package session

import (
	"time"

	"github.com/google/uuid"
)

type Session struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	StartDate string    `json:"start_date"`
	EndDate   string    `json:"end_date"`
	IsActive  bool      `json:"is_active"`
	CreatedAt time.Time `json:"created_at"`
}

type CreateRequest struct {
	Name      string `json:"name"       binding:"required,min=4,max=20"`
	StartDate string `json:"start_date" binding:"required"`
	EndDate   string `json:"end_date"   binding:"required"`
	// Activating on create is the common case when a school onboards mid-year.
	Activate bool `json:"activate"`
}
