package appointment

import (
	slotdomain "booking-service/internal/domain/slot"
	"errors"
	"testing"
	"time"
)

func TestPlanMeetingReopen(t *testing.T) {
	window := MeetingWindow{Early: 15 * time.Minute, Late: 60 * time.Minute}
	start := int64(10 * 60 * 60 * 1000)
	end := start + int64(time.Hour/time.Millisecond)
	minute := int64(time.Minute / time.Millisecond)
	completedAt := end + 5*minute
	slot := slotdomain.ExpertSlot{StartTime: start, EndTime: end}
	confirmed := Appointment{ExpertID: "expert-1", Status: AppointmentStatusConfirmed}

	cases := []struct {
		name      string
		appt      Appointment
		expertID  string
		now       int64
		wantErr   error
		wantUntil int64
	}{
		{"closed confirmed room reopens", confirmed, "expert-1", end + 61*minute, nil, end + 61*minute + 60*minute},
		{"completed session reopens", Appointment{ExpertID: "expert-1", Status: AppointmentStatusCompleted, SessionCompletedAt: &completedAt}, "expert-1", end + 180*minute, nil, end + 240*minute},
		{"other expert cannot reopen", confirmed, "expert-2", end + 61*minute, ErrRoomReopenForbidden, 0},
		{"open room cannot be reopened", confirmed, "expert-1", start + 30*minute, ErrRoomNotReopenable, 0},
		{"too early room cannot be reopened", confirmed, "expert-1", start - 60*minute, ErrRoomNotReopenable, 0},
		{"pending payment cannot be reopened", Appointment{ExpertID: "expert-1", Status: AppointmentStatusPendingPayment}, "expert-1", end + 61*minute, ErrRoomNotReopenable, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := PlanMeetingReopen(tc.appt, slot, tc.expertID, window, tc.now)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if got.ReopenedUntil != tc.wantUntil {
				t.Errorf("ReopenedUntil = %d, want %d", got.ReopenedUntil, tc.wantUntil)
			}
			if _, ok := got.AppointmentUpdates["session_completed_at"]; ok {
				t.Errorf("reopen must not touch session_completed_at")
			}
			if _, ok := got.AppointmentUpdates["status"]; ok {
				t.Errorf("reopen must not change status")
			}
		})
	}
}
