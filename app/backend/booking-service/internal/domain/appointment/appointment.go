package appointment

import "gorm.io/gorm"

type AppointmentStatus int

const (
	AppointmentStatusPendingPayment AppointmentStatus = 0 // "PENDING_PAYMENT"
	AppointmentStatusConfirmed      AppointmentStatus = 1 // "CONFIRMED"
	AppointmentStatusCancelled      AppointmentStatus = 2 // "CANCELLED"
	AppointmentStatusCompleted      AppointmentStatus = 3 // "COMPLETED"
)

func (s AppointmentStatus) String() string {
	statuses := [...]string{"PENDING_PAYMENT", "CONFIRMED", "CANCELLED", "COMPLETED"}
	if int(s) >= 0 && int(s) < len(statuses) {
		return statuses[s]
	}
	return "UNKNOWN"
}

// Appointment - Cuộc hẹn đã đặt
type Appointment struct {
	AppointmentID      string            `json:"appointment_id"      gorm:"column:appointment_id;primaryKey;type:uuid"`
	SlotID             string            `json:"slot_id"             gorm:"column:slot_id;type:uuid;index"`
	PatientID          string            `json:"patient_id"          gorm:"column:patient_id;type:uuid;not null"`
	ExpertID           string            `json:"expert_id"           gorm:"column:expert_id;type:uuid;not null"`
	CancellationReason string            `json:"cancellation_reason" gorm:"column:cancellation_reason"`
	CancelledBy        *string           `json:"cancelled_by"        gorm:"column:cancelled_by;type:varchar(50)"` // SYSTEM / PATIENT / EXPERT
	Status             AppointmentStatus `json:"status"              gorm:"column:status;type:smallint;default:0"`
	StatusLabel        string            `json:"status_label"        gorm:"-"` // Tự động điền bởi AfterFind hook
	// Price / StartTime / EndTime lấy từ bảng Slot qua JOIN: chỉ đọc (`->`), không tạo cột (`-:migration`).
	// Không dùng `gorm:"-"` vì tag đó làm GORM bỏ qua cột khi Scan, trả về 0.
	Price     float64 `json:"price"      gorm:"->;-:migration"`
	StartTime int64   `json:"start_time" gorm:"->;-:migration"`
	EndTime   int64   `json:"end_time"   gorm:"->;-:migration"`
	// Slot: thông tin slot khám (giờ, thời lượng, giá), điền sau khi đọc bằng FillSlot.
	Slot *SlotInfo `json:"slot,omitempty" gorm:"-"`
	// HasMedicalRecord: chuyên gia đã ghi bệnh án cho lịch hẹn này chưa (EXISTS trên Booking_Medical_Records).
	HasMedicalRecord bool `json:"has_medical_record" gorm:"->;-:migration"`
	// MeetingStatus: too_early | open | too_late cho lịch hẹn CONFIRMED; rỗng khi không có phòng họp.
	MeetingStatus string `json:"meeting_status,omitempty" gorm:"-"`
	MeetingLink   string `json:"meeting_link"        gorm:"column:meeting_link"`
	// MeetingToken: mã phòng họp sinh khi thanh toán thành công; MeetingLink = <MEETING_BASE_URL>/<token>.
	MeetingToken *string `json:"-" gorm:"column:meeting_token;type:varchar(64);uniqueIndex"`
	// SessionCompletedAt: thời điểm chuyên gia kết thúc buổi tư vấn hợp lệ (đủ thời gian có mặt).
	SessionCompletedAt *int64 `json:"session_completed_at" gorm:"column:session_completed_at"` // Unix ms, nullable
	// MeetingReopenedUntil: chuyên gia tự mở lại phòng đã đóng để gọi thêm giờ, phòng mở tới mốc này (Unix ms).
	// Chỉ mở cửa sổ vào phòng; không đổi SessionCompletedAt và không chi trả thêm.
	MeetingReopenedUntil *int64          `json:"meeting_reopened_until" gorm:"column:meeting_reopened_until"` // Unix ms, nullable
	SpecializationID     *string         `json:"specialization_id"   gorm:"column:specialization_id;type:uuid"`
	SpecializationName   string          `json:"specialization_name" gorm:"column:specialization_name;type:varchar(255)"`
	Patient              PatientSnapshot `json:"patient"             gorm:"embedded;embeddedPrefix:patient_"`
	// Expert / PatientAccount: hồ sơ chuyên gia và tài khoản đã đặt lịch, lấy từ profile-service qua
	// gRPC mỗi lần đọc lịch hẹn (không lưu DB). nil khi profile-service không trả về.
	Expert         *ParticipantProfile `json:"expert,omitempty"          gorm:"-"`
	PatientAccount *ParticipantProfile `json:"patient_account,omitempty" gorm:"-"`
	CreatedAt      int64               `json:"created_at"          gorm:"column:created_at"`   // Unix ms
	UpdatedAt      int64               `json:"updated_at"          gorm:"column:updated_at"`   // Unix ms
	ConfirmedAt    *int64              `json:"confirmed_at"        gorm:"column:confirmed_at"` // Unix ms, nullable
	// Payment: order thanh toán đại diện của lịch hẹn, lấy từ payment-service qua gRPC mỗi lần đọc
	// (không lưu DB). nil khi chưa có order hoặc payment-service không trả về.
	Payment *PaymentSummary `json:"payment,omitempty" gorm:"-"`
}

// SlotInfo - Slot khám của lịch hẹn (giờ bắt đầu/kết thúc theo Unix ms, thời lượng, giá).
type SlotInfo struct {
	SlotID          string  `json:"slot_id"`
	StartTime       int64   `json:"start_time"`
	EndTime         int64   `json:"end_time"`
	DurationMinutes int64   `json:"duration_minutes"`
	Price           float64 `json:"price"`
}

// FillSlot dựng Slot từ các cột slot đã JOIN; bỏ qua khi chưa đọc được giờ khám.
func (a *Appointment) FillSlot() {
	if a.StartTime == 0 {
		return
	}
	info := SlotInfo{SlotID: a.SlotID, StartTime: a.StartTime, EndTime: a.EndTime, Price: a.Price}
	if a.EndTime > a.StartTime {
		info.DurationMinutes = (a.EndTime - a.StartTime) / 60_000
	}
	a.Slot = &info
}

// PatientSnapshot - Hồ sơ người khám tại thời điểm đặt lịch, lấy từ profile-service qua gRPC.
// Lưu bản sao để cuộc hẹn không đổi khi hồ sơ gốc bị sửa sau này. Cuộc hẹn cũ để trống.
type PatientSnapshot struct {
	RecordID     *string `json:"record_id"     gorm:"column:record_id;type:uuid"`
	FullName     string  `json:"full_name"     gorm:"column:full_name;type:varchar(255)"`
	DateOfBirth  string  `json:"date_of_birth" gorm:"column:date_of_birth;type:varchar(10)"` // YYYY-MM-DD
	Gender       string  `json:"gender"        gorm:"column:gender;type:varchar(20)"`
	PhoneNumber  string  `json:"phone_number"  gorm:"column:phone_number;type:varchar(20)"`
	Email        string  `json:"email"         gorm:"column:email;type:varchar(255)"`
	Relationship string  `json:"relationship"  gorm:"column:relationship;type:varchar(20)"`
}

// PaymentSummary - Số tiền thanh toán của lịch hẹn, lấy từ payment-service (gRPC GetAppointmentPayments):
// order SUCCESS nếu có, không thì order mới nhất.
type PaymentSummary struct {
	OrderID   string `json:"order_id"`
	AmountVND int64  `json:"amount_vnd"`
	Status    string `json:"status"` // PENDING | SUCCESS | FAILED | EXPIRED
	Gateway   string `json:"gateway"`
	PaidAt    *int64 `json:"paid_at"` // Unix ms, nil khi chưa thanh toán
}

// ParticipantProfile - Thông tin hiển thị hiện tại của chuyên gia hoặc tài khoản đặt lịch, lấy từ
// profile-service (gRPC GetProfileSummaries). Khác PatientSnapshot: không chụp lại lúc đặt lịch mà
// luôn phản ánh hồ sơ mới nhất.
type ParticipantProfile struct {
	AuthID             string `json:"auth_id"`
	Role               string `json:"role"`
	FullName           string `json:"full_name"`
	AvatarURL          string `json:"avatar_url,omitempty"`
	Email              string `json:"email,omitempty"`
	PhoneNumber        string `json:"phone_number,omitempty"`
	VerificationStatus string `json:"verification_status,omitempty"`
}

// AttachProfiles gắn hồ sơ chuyên gia và tài khoản đặt lịch từ kết quả tra cứu theo auth id.
func (a *Appointment) AttachProfiles(profiles map[string]ParticipantProfile) {
	if profile, ok := profiles[a.ExpertID]; ok {
		a.Expert = &profile
	}
	if profile, ok := profiles[a.PatientID]; ok {
		a.PatientAccount = &profile
	}
}

func (Appointment) TableName() string { return "Booking_Appointments" }

// AfterFind - GORM hook: tự động chạy sau mỗi lần SELECT từ DB
func (a *Appointment) AfterFind(tx *gorm.DB) error {
	a.StatusLabel = a.Status.String()
	return nil
}
