package appointment

import (
	slotdomain "booking-service/internal/domain/slot"
	"errors"
	"fmt"
)

var (
	ErrRoomReopenForbidden = errors.New("only the appointment's expert can reopen the meeting room")
	ErrRoomNotReopenable   = errors.New("meeting room cannot be reopened")
)

type RoomReopenTransition struct {
	AppointmentUpdates map[string]interface{}
	ReopenedUntil      int64
}

// PlanMeetingReopen cho chuyên gia mở lại phòng đã đóng để gọi thêm giờ, khi chuyên gia tự nguyện.
// Chỉ đặt MeetingReopenedUntil; SessionCompletedAt, trạng thái và chi trả không thay đổi.
// Điều kiện: đúng chuyên gia, lịch hẹn đã thanh toán, phòng đang đóng (quá giờ hoặc buổi đã hoàn thành).
func PlanMeetingReopen(appointment Appointment, slot slotdomain.ExpertSlot, expertID string, window MeetingWindow, nowMs int64) (*RoomReopenTransition, error) {
	if appointment.ExpertID != expertID {
		return nil, ErrRoomReopenForbidden
	}
	appointment.StartTime = slot.StartTime
	appointment.EndTime = slot.EndTime

	status := window.MeetingStatus(appointment, nowMs)
	if status == MeetingStatusOpen {
		return nil, fmt.Errorf("%w: room is already open", ErrRoomNotReopenable)
	}
	if appointment.Status != AppointmentStatusConfirmed && appointment.Status != AppointmentStatusCompleted {
		return nil, fmt.Errorf("%w: status %s", ErrRoomNotReopenable, appointment.Status.String())
	}
	if appointment.SessionCompletedAt == nil && status != MeetingStatusTooLate {
		return nil, fmt.Errorf("%w: room is not closed yet", ErrRoomNotReopenable)
	}

	reopenedUntil := nowMs + window.Late.Milliseconds()
	return &RoomReopenTransition{
		AppointmentUpdates: map[string]interface{}{
			"meeting_reopened_until": reopenedUntil,
			"updated_at":             nowMs,
		},
		ReopenedUntil: reopenedUntil,
	}, nil
}
