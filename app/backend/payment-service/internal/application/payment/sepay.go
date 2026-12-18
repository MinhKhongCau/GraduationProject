package payment

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	paymentdomain "payment-service/internal/domain/payment"

	"github.com/google/uuid"
)

// ---- Checkout dạng form POST (SePay Payment Gateway) ----

// CheckoutOrder là dữ liệu order cần để dựng form thanh toán.
type CheckoutOrder struct {
	OrderID     uuid.UUID
	Amount      int64
	Description string
}

// FormField là một input ẩn của form thanh toán (giữ thứ tự).
type FormField struct {
	Name  string
	Value string
}

// CheckoutForm là form trình duyệt POST sang cổng thanh toán.
type CheckoutForm struct {
	Action string
	Fields []FormField
}

// CheckoutFormGateway (tuỳ chọn): cổng thanh toán khởi tạo bằng form POST có chữ ký (SePay).
type CheckoutFormGateway interface {
	CheckoutForm(order CheckoutOrder) (*CheckoutForm, error)
}

var (
	ErrCheckoutFormUnsupported = errors.New("payment gateway does not use a checkout form")
	ErrPaymentOrderNotPayable  = errors.New("payment order is not payable")
)

// ---- IPN của SePay Payment Gateway ----

// SePayIPN là phần IPN SePay cần để chốt order (đã xác thực X-Secret-Key ở tầng HTTP).
type SePayIPN struct {
	NotificationType  string
	InvoiceNumber     string
	SePayOrderID      string
	OrderStatus       string
	OrderAmount       string
	TransactionID     string
	TransactionStatus string
	TransactionAmount string
	TransactionDate   string
}

// SePayOutcome cho biết IPN đã làm gì; mọi outcome đều trả 200 cho SePay.
type SePayOutcome string

const (
	SePayOutcomeSettled          SePayOutcome = "SETTLED"
	SePayOutcomeAlreadyProcessed SePayOutcome = "ALREADY_PROCESSED"
	// SePayOutcomeIgnored: loại thông báo không cần xử lý (ví dụ TRANSACTION_VOID).
	SePayOutcomeIgnored SePayOutcome = "IGNORED"
)

const (
	SePayNotificationOrderPaid = "ORDER_PAID"
	// SePayTransactionPrefix đứng trước transaction_id SePay khi lưu gateway_txn_ref (chống replay).
	SePayTransactionPrefix = "SEPAY-"
)

var ErrInvalidSePayIPN = errors.New("invalid sepay ipn")

// SePayUsecase gồm các thao tác riêng của SePay Payment Gateway.
type SePayUsecase interface {
	BuildCheckoutForm(ctx context.Context, orderID uuid.UUID) (*CheckoutForm, error)
	ProcessSePayIPN(ctx context.Context, notification SePayIPN) (SePayOutcome, error)
	// GetSePayReturn trả trạng thái thanh toán + lịch hẹn cho trang payment-result. Nếu order còn
	// chờ, hỏi REST API SePay và chốt order khi SePay báo đã thanh toán (dự phòng khi IPN không
	// tới được, ví dụ chạy localhost).
	GetSePayReturn(ctx context.Context, orderID uuid.UUID) (*PaymentReturnResult, error)
}

// SePayRemoteOrder là trạng thái một đơn tra từ REST API SePay (order/detail/{invoice}).
type SePayRemoteOrder struct {
	SePayOrderID      string
	OrderStatus       string
	OrderAmount       string
	TransactionID     string
	TransactionStatus string
	TransactionAmount string
	TransactionDate   string
}

// SePayOrderLookup (tuỳ chọn): cổng tra được trạng thái đơn qua REST. Trả nil, nil khi SePay chưa
// có đơn (khách chưa chọn phương thức thanh toán).
type SePayOrderLookup interface {
	LookupSePayOrder(ctx context.Context, invoiceNumber string) (*SePayRemoteOrder, error)
}

// sePayPaidOrderStatuses: order_status SePay coi là đã thu tiền (IPN mẫu dùng CAPTURED; SDK Node
// lọc theo COMPLETED).
var sePayPaidOrderStatuses = map[string]bool{"CAPTURED": true, "COMPLETED": true}

// BuildCheckoutForm dựng form đã ký cho order đang chờ thanh toán. payment_url của order SePay
// trỏ tới trang của payment-service, trang này tự submit form sang SePay.
func (u *paymentUsecase) BuildCheckoutForm(ctx context.Context, orderID uuid.UUID) (*CheckoutForm, error) {
	gateway, ok := u.vnpayClient.(CheckoutFormGateway)
	if !ok {
		return nil, ErrCheckoutFormUnsupported
	}
	order, err := u.repo.GetByID(orderID)
	if err != nil {
		return nil, ErrPaymentOrderNotFound
	}
	now := u.clock()
	if order.Gateway != u.gatewayName {
		return nil, fmt.Errorf("%w: order was created for gateway %s", ErrPaymentOrderNotPayable, order.Gateway)
	}
	if order.Status != paymentdomain.OrderStatusPending || paymentdomain.IsOrderExpired(now, order.ExpiresAt) {
		return nil, fmt.Errorf("%w: order status is %s", ErrPaymentOrderNotPayable, order.Status.String())
	}
	return gateway.CheckoutForm(CheckoutOrder{
		OrderID:     order.ID,
		Amount:      order.GrossAmount.Int64(),
		Description: fmt.Sprintf("Thanh toan MindCare don hang %s", order.ID.String()),
	})
}

// ProcessSePayIPN chốt order khi SePay báo ORDER_PAID, qua đúng luồng settlement của VNPay IPN
// (kiểm tra số tiền, chống replay, duplicate capture, escrow, outbox). SePay không gửi IPN cho
// giao dịch thất bại: order không thanh toán sẽ hết hạn như cũ.
func (u *paymentUsecase) ProcessSePayIPN(ctx context.Context, notification SePayIPN) (SePayOutcome, error) {
	if !strings.EqualFold(strings.TrimSpace(notification.NotificationType), SePayNotificationOrderPaid) {
		return SePayOutcomeIgnored, nil
	}
	orderID, err := paymentdomain.OrderIDFromSePayInvoice(notification.InvoiceNumber)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidSePayIPN, err)
	}
	amount, err := parseSePayAmount(notification.OrderAmount, notification.TransactionAmount)
	if err != nil {
		return "", err
	}
	txnID := strings.TrimSpace(notification.TransactionID)
	if txnID == "" {
		txnID = strings.TrimSpace(notification.SePayOrderID)
	}
	if txnID == "" {
		return "", fmt.Errorf("%w: missing transaction_id", ErrInvalidSePayIPN)
	}

	evidence := gatewayIPNEvidence{
		OrderReference:    orderID.String(),
		TransactionNumber: SePayTransactionPrefix + txnID,
		ResponseCode:      "00",
		TransactionStatus: truncateSePayField(strings.TrimSpace(notification.TransactionStatus), 10),
		PaymentDate:       sePayPaymentDate(notification.TransactionDate),
	}
	alreadyProcessed, err := u.settleGatewayCallback(ctx, orderID, amount, true, evidence)
	if err != nil {
		return "", err
	}
	if alreadyProcessed {
		return SePayOutcomeAlreadyProcessed, nil
	}
	return SePayOutcomeSettled, nil
}

// parseSePayAmount đọc số tiền VND ("50000" hoặc "50000.00"); thử order_amount trước.
func parseSePayAmount(values ...string) (int64, error) {
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		whole, fraction, _ := strings.Cut(value, ".")
		if strings.Trim(fraction, "0") != "" {
			return 0, fmt.Errorf("%w: amount %q is not a whole VND amount", ErrInvalidSePayIPN, value)
		}
		amount, err := strconv.ParseInt(whole, 10, 64)
		if err != nil || amount <= 0 {
			return 0, fmt.Errorf("%w: invalid amount %q", ErrInvalidSePayIPN, value)
		}
		return amount, nil
	}
	return 0, fmt.Errorf("%w: missing amount", ErrInvalidSePayIPN)
}

// sePayPaymentDate đổi "2006-01-02 15:04:05" sang yyyyMMddHHmmss như VNPay (varchar(14)).
func sePayPaymentDate(value string) string {
	parsed, err := time.Parse("2006-01-02 15:04:05", strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return parsed.Format("20060102150405")
}

func truncateSePayField(value string, max int) string {
	if len(value) > max {
		return value[:max]
	}
	return value
}

// GetSePayReturn xem phần mô tả ở SePayUsecase.
func (u *paymentUsecase) GetSePayReturn(ctx context.Context, orderID uuid.UUID) (*PaymentReturnResult, error) {
	order, err := u.repo.GetByID(orderID)
	if err != nil || order.Gateway != paymentdomain.GatewaySePay {
		return nil, ErrPaymentOrderNotFound
	}
	if order.Status == paymentdomain.OrderStatusPending && u.syncSePayOrder(ctx, order) {
		if reloaded, err := u.repo.GetByID(orderID); err == nil {
			order = reloaded
		}
	}
	responseCode := ""
	if order.Status == paymentdomain.OrderStatusSuccess {
		responseCode = "00"
	}
	return u.paymentReturnResult(ctx, order, responseCode), nil
}

// syncSePayOrder hỏi REST API SePay; nếu đơn đã thanh toán thì chốt qua ProcessSePayIPN (idempotent
// với IPN thật). Lỗi tra cứu chỉ ghi log để trang kết quả vẫn trả trạng thái hiện tại.
func (u *paymentUsecase) syncSePayOrder(ctx context.Context, order *paymentdomain.PaymentOrder) bool {
	lookup, ok := u.vnpayClient.(SePayOrderLookup)
	if !ok {
		return false
	}
	invoice := paymentdomain.SePayInvoiceNumber(order.ID)
	remote, err := lookup.LookupSePayOrder(ctx, invoice)
	if err != nil {
		log.Printf("[sepay] lookup order %s failed: %v", invoice, err)
		return false
	}
	if remote == nil {
		return false
	}
	status := strings.ToUpper(strings.TrimSpace(remote.OrderStatus))
	if !sePayPaidOrderStatuses[status] {
		log.Printf("[sepay] order %s status on SePay is %q, not settling", invoice, remote.OrderStatus)
		return false
	}
	outcome, err := u.ProcessSePayIPN(ctx, SePayIPN{
		NotificationType:  SePayNotificationOrderPaid,
		InvoiceNumber:     invoice,
		SePayOrderID:      remote.SePayOrderID,
		OrderStatus:       remote.OrderStatus,
		OrderAmount:       remote.OrderAmount,
		TransactionID:     remote.TransactionID,
		TransactionStatus: remote.TransactionStatus,
		TransactionAmount: remote.TransactionAmount,
		TransactionDate:   remote.TransactionDate,
	})
	if err != nil {
		log.Printf("[sepay] settle order %s from REST status failed: %v", invoice, err)
		return false
	}
	log.Printf("[sepay] order %s settled from REST lookup: %s", invoice, outcome)
	return true
}
