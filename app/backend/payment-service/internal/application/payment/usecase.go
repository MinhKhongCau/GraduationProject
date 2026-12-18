package payment

import (
	"context"
	"payment-service/internal/application/managedscope"
	"payment-service/internal/application/readquery"
	"payment-service/internal/domain/money"
	paymentdomain "payment-service/internal/domain/payment"
	walletdomain "payment-service/internal/domain/wallet"
	"time"

	"github.com/google/uuid"
)

type Usecase interface {
	// CreateOrder creates a VNPay payment order for a booking appointment.
	CreateOrder(ctx context.Context, payerID uuid.UUID, appointmentID string, ipAddr string) (*paymentdomain.PaymentOrder, string, error)
	ProcessIPN(ctx context.Context, params map[string][]string) (bool, error)
	// ListCompensationCases/GetCompensationCase chỉ trả hồ sơ thuộc chuyên gia do adminID quản lý.
	ListCompensationCases(ctx context.Context, adminID uuid.UUID, filter CompensationCaseFilter) (*CompensationCasePage, error)
	GetCompensationCase(ctx context.Context, adminID, caseID uuid.UUID) (*CompensationCase, error)
}

// ReadUsecase: bệnh nhân xem đơn thanh toán của chính mình.
type ReadUsecase interface {
	ListPaymentOrders(ctx context.Context, filter PaymentOrderFilter) (*readquery.Page[PaymentOrderView], error)
	GetPaymentOrder(ctx context.Context, payerID, orderID uuid.UUID) (*PaymentOrderView, error)
	SummarizePatientOrders(ctx context.Context, filter PaymentOrderFilter) (*PatientOrderSummary, error)
}

// ManageUsecase: chuyên gia xem doanh thu của mình; Admin quản lý giao dịch của các chuyên gia
// mình đã duyệt.
type ManageUsecase interface {
	ListExpertOrders(ctx context.Context, expertID uuid.UUID, filter PaymentOrderFilter) (*readquery.Page[ExpertPaymentOrderView], error)
	GetExpertOrder(ctx context.Context, expertID, orderID uuid.UUID) (*ExpertPaymentOrderView, error)
	SummarizeExpertOrders(ctx context.Context, expertID uuid.UUID, filter PaymentOrderFilter) (*ExpertOrderSummary, error)

	ListAdminOrders(ctx context.Context, adminID uuid.UUID, filter PaymentOrderFilter) (*readquery.Page[AdminPaymentOrderView], error)
	GetAdminOrder(ctx context.Context, adminID, orderID uuid.UUID) (*AdminPaymentOrderView, error)
	SummarizeAdminOrders(ctx context.Context, adminID uuid.UUID, filter PaymentOrderFilter) (*AdminOrderSummary, error)
	ReviewOrder(ctx context.Context, adminID, orderID uuid.UUID, action paymentdomain.CompensationStatus, note string) (*CompensationCase, error)
	ResolveCompensationCase(ctx context.Context, adminID, caseID uuid.UUID, note string) (*CompensationCase, error)
}

type PaymentGateway interface {
	GeneratePaymentURL(txnRef string, amount int64, ipAddr, desc string, createdAt, expiresAt int64) string
	VerifyChecksum(params map[string][]string) bool
}

// DefaultGatewayName là giá trị payment_orders.gateway khi cổng không tự khai báo tên (VNPay).
const DefaultGatewayName = paymentdomain.GatewayVNPay

// GatewayNamer (tuỳ chọn): cổng thanh toán khai báo tên lưu vào payment_orders.gateway.
type GatewayNamer interface {
	GatewayName() string
}

func resolveGatewayName(gateway PaymentGateway) string {
	if namer, ok := gateway.(GatewayNamer); ok {
		if name := namer.GatewayName(); name != "" {
			return name
		}
	}
	return DefaultGatewayName
}

type Repository interface {
	Create(order *paymentdomain.PaymentOrder) error
	GetByID(orderID uuid.UUID) (*paymentdomain.PaymentOrder, error)
	GetByGatewayTxnRef(ref string) (*paymentdomain.PaymentOrder, error)
	GetSuccessfulByAppointment(ctx context.Context, appointmentID uuid.UUID) (*paymentdomain.PaymentOrder, error)
	Update(order *paymentdomain.PaymentOrder) error
}

type UnitOfWork interface {
	WithinTx(ctx context.Context, fn func(tx Tx) error) error
}

type Tx interface {
	GetOrder(ctx context.Context, orderID uuid.UUID) (*paymentdomain.PaymentOrder, error)
	GetOrderForUpdate(ctx context.Context, orderID uuid.UUID) (*paymentdomain.PaymentOrder, error)
	ListOrdersForAppointmentForUpdate(ctx context.Context, appointmentID uuid.UUID) ([]paymentdomain.PaymentOrder, error)
	CreateOrder(ctx context.Context, order *paymentdomain.PaymentOrder) error
	GetGatewayTxnRef(ctx context.Context, ref string) (*paymentdomain.PaymentOrder, error)
	UpdateOrder(ctx context.Context, order *paymentdomain.PaymentOrder) error
	ExpireOtherPendingOrders(ctx context.Context, appointmentID, exceptOrderID uuid.UUID) error
	SaveOutboxEvent(ctx context.Context, event *paymentdomain.OutboxEvent) error
	CreditWalletPending(ctx context.Context, userID uuid.UUID, amount money.Money, refID uuid.UUID, idempotencyKey string) error
	DebitWalletPending(ctx context.Context, userID uuid.UUID, amount money.Money, refID uuid.UUID, idempotencyKey string) error
	AdjustWallet(ctx context.Context, userID uuid.UUID, availableDelta, pendingDelta money.Money, txType walletdomain.TransactionType, refID uuid.UUID, idempotencyKey string) error
	HasWalletTransaction(ctx context.Context, idempotencyKey string) (bool, error)
	SaveCompensationCase(ctx context.Context, compensationCase *paymentdomain.PaymentCompensationCase) error
}

type paymentUsecase struct {
	repo          Repository
	uow           UnitOfWork
	vnpayClient   PaymentGateway
	bookingClient BookingServiceClient
	orderTTL      time.Duration
	minimumWindow time.Duration
	clock         func() time.Time
	// managedExperts cho biết Admin quản lý những chuyên gia nào (profile-service).
	managedExperts managedscope.Resolver
	// profiles/appointments ghép tên và giờ khám vào danh sách giao dịch (tuỳ chọn).
	profiles     ProfileDirectory
	appointments AppointmentDirectory
	// systemWalletUserID là ví của hệ thống: giữ tiền bệnh nhân trả cho tới khi buổi tư vấn hoàn tất.
	systemWalletUserID uuid.UUID
	// gatewayName lưu vào payment_orders.gateway (VNPAY | SEPAY).
	gatewayName string
}

func NewUsecase(repo Repository, uow UnitOfWork, vnpayClient PaymentGateway, bookingClient BookingServiceClient) Usecase {
	return NewUsecaseWithOptions(repo, uow, vnpayClient, bookingClient, Options{})
}

type Options struct {
	OrderTTL       time.Duration
	MinimumWindow  time.Duration
	Clock          func() time.Time
	ManagedExperts managedscope.Resolver
	Profiles       ProfileDirectory
	Appointments   AppointmentDirectory
	// SystemWalletUserID mặc định là DefaultSystemWalletUserID nếu không cấu hình.
	SystemWalletUserID uuid.UUID
}

func NewUsecaseWithOptions(repo Repository, uow UnitOfWork, vnpayClient PaymentGateway, bookingClient BookingServiceClient, options Options) Usecase {
	if options.OrderTTL <= 0 {
		options.OrderTTL = 15 * time.Minute
	}
	if options.MinimumWindow <= 0 {
		options.MinimumWindow = time.Minute
	}
	if options.Clock == nil {
		options.Clock = time.Now
	}
	if options.SystemWalletUserID == uuid.Nil {
		options.SystemWalletUserID = DefaultSystemWalletUserID
	}
	return &paymentUsecase{
		repo:           repo,
		uow:            uow,
		vnpayClient:    vnpayClient,
		gatewayName:    resolveGatewayName(vnpayClient),
		bookingClient:  bookingClient,
		orderTTL:       options.OrderTTL,
		minimumWindow:  options.MinimumWindow,
		clock:          options.Clock,
		managedExperts: options.ManagedExperts,
		profiles:       options.Profiles,
		appointments:   options.Appointments,

		systemWalletUserID: options.SystemWalletUserID,
	}
}
