package payment

import (
	"context"
	"errors"
	"testing"
	"time"

	paymentdomain "payment-service/internal/domain/payment"

	"github.com/google/uuid"
)

type fakeSePayGateway struct {
	orders    []CheckoutOrder
	remote    *SePayRemoteOrder
	remoteErr error
	lookups   []string
}

func (g *fakeSePayGateway) LookupSePayOrder(ctx context.Context, invoiceNumber string) (*SePayRemoteOrder, error) {
	g.lookups = append(g.lookups, invoiceNumber)
	return g.remote, g.remoteErr
}

func (*fakeSePayGateway) GeneratePaymentURL(txnRef string, amount int64, ipAddr, desc string, createdAt, expiresAt int64) string {
	return "http://gateway.local/sepay-checkout/" + txnRef
}
func (*fakeSePayGateway) VerifyChecksum(map[string][]string) bool { return false }
func (*fakeSePayGateway) GatewayName() string                     { return paymentdomain.GatewaySePay }
func (g *fakeSePayGateway) CheckoutForm(order CheckoutOrder) (*CheckoutForm, error) {
	g.orders = append(g.orders, order)
	return &CheckoutForm{Action: "https://pay-sandbox.sepay.vn/v1/checkout/init", Fields: []FormField{{Name: "order_amount", Value: "1000"}}}, nil
}

func newSePayTestUsecase(t *testing.T) (*fakePaymentRepo, *fakeSePayGateway, SePayUsecase) {
	t.Helper()
	appointmentID := uuid.New()
	repo := newReturnTestRepo(&appointmentID)
	repo.order.Gateway = paymentdomain.GatewaySePay
	gateway := &fakeSePayGateway{}
	uc := NewUsecase(repo, repo, gateway, &fakeBookingClient{})
	return repo, gateway, uc.(SePayUsecase)
}

func paidIPN(orderID uuid.UUID, amount string) SePayIPN {
	return SePayIPN{
		NotificationType:  "ORDER_PAID",
		InvoiceNumber:     paymentdomain.SePayInvoiceNumber(orderID),
		SePayOrderID:      "NPSETVI00101000042R",
		OrderStatus:       "CAPTURED",
		OrderAmount:       amount,
		TransactionID:     "68ba94ac80123",
		TransactionStatus: "APPROVED",
		TransactionAmount: "1000",
		TransactionDate:   "2026-12-18 10:15:30",
	}
}

func TestBuildCheckoutFormForPendingSePayOrder(t *testing.T) {
	repo, gateway, uc := newSePayTestUsecase(t)

	form, err := uc.BuildCheckoutForm(context.Background(), repo.order.ID)
	if err != nil {
		t.Fatalf("BuildCheckoutForm returned error: %v", err)
	}
	if form.Action == "" || len(gateway.orders) != 1 {
		t.Fatalf("unexpected form %+v / calls %d", form, len(gateway.orders))
	}
	if got := gateway.orders[0]; got.OrderID != repo.order.ID || got.Amount != 1000 || got.Description == "" {
		t.Fatalf("unexpected checkout order: %+v", got)
	}
}

func TestBuildCheckoutFormRejectsUnpayableOrders(t *testing.T) {
	repo, _, uc := newSePayTestUsecase(t)

	repo.order.ExpiresAt = time.Now().Add(-time.Minute).UnixMilli()
	if _, err := uc.BuildCheckoutForm(context.Background(), repo.order.ID); !errors.Is(err, ErrPaymentOrderNotPayable) {
		t.Fatalf("expired order: err = %v", err)
	}
	repo.order.ExpiresAt = time.Now().Add(5 * time.Minute).UnixMilli()
	repo.order.Status = paymentdomain.OrderStatusSuccess
	if _, err := uc.BuildCheckoutForm(context.Background(), repo.order.ID); !errors.Is(err, ErrPaymentOrderNotPayable) {
		t.Fatalf("paid order: err = %v", err)
	}
	repo.order.Status = paymentdomain.OrderStatusPending
	repo.order.Gateway = paymentdomain.GatewayVNPay
	if _, err := uc.BuildCheckoutForm(context.Background(), repo.order.ID); !errors.Is(err, ErrPaymentOrderNotPayable) {
		t.Fatalf("vnpay order: err = %v", err)
	}
	if _, err := uc.BuildCheckoutForm(context.Background(), uuid.New()); !errors.Is(err, ErrPaymentOrderNotFound) {
		t.Fatalf("missing order: err = %v", err)
	}
}

func TestBuildCheckoutFormUnsupportedForVNPay(t *testing.T) {
	repo := newReturnTestRepo(nil)
	uc := NewUsecase(repo, repo, fakeVNPayLikeGateway{}, &fakeBookingClient{}).(SePayUsecase)
	if _, err := uc.BuildCheckoutForm(context.Background(), repo.order.ID); !errors.Is(err, ErrCheckoutFormUnsupported) {
		t.Fatalf("err = %v, want ErrCheckoutFormUnsupported", err)
	}
}

func TestProcessSePayIPNSettlesOrderThroughSharedFlow(t *testing.T) {
	repo, _, uc := newSePayTestUsecase(t)

	outcome, err := uc.ProcessSePayIPN(context.Background(), paidIPN(repo.order.ID, "1000.00"))
	if err != nil {
		t.Fatalf("ProcessSePayIPN returned error: %v", err)
	}
	if outcome != SePayOutcomeSettled || repo.order.Status != paymentdomain.OrderStatusSuccess {
		t.Fatalf("outcome=%s status=%v", outcome, repo.order.Status)
	}
	if repo.order.GatewayTxnRef != "SEPAY-68ba94ac80123" || repo.order.GatewayPaymentDate != "20261218101530" || repo.order.GatewayTransactionStatus != "APPROVED" {
		t.Fatalf("unexpected evidence ref=%q date=%q status=%q", repo.order.GatewayTxnRef, repo.order.GatewayPaymentDate, repo.order.GatewayTransactionStatus)
	}
	assertOnlyBookingConfirmOutbox(t, repo)

	again, err := uc.ProcessSePayIPN(context.Background(), paidIPN(repo.order.ID, "1000.00"))
	if err != nil || again != SePayOutcomeAlreadyProcessed {
		t.Fatalf("retry outcome=%s err=%v, want ALREADY_PROCESSED", again, err)
	}
	assertOnlyBookingConfirmOutbox(t, repo)
}

func TestProcessSePayIPNRejectsBadInput(t *testing.T) {
	repo, _, uc := newSePayTestUsecase(t)

	mismatch := paidIPN(repo.order.ID, "999")
	if _, err := uc.ProcessSePayIPN(context.Background(), mismatch); err == nil {
		t.Fatal("expected amount mismatch error")
	}
	for name, ipn := range map[string]SePayIPN{
		"foreign invoice": func() SePayIPN { n := paidIPN(repo.order.ID, "1000"); n.InvoiceNumber = "INV_001"; return n }(),
		"fractional":      paidIPN(repo.order.ID, "1000.50"),
		"no transaction": func() SePayIPN {
			n := paidIPN(repo.order.ID, "1000")
			n.TransactionID, n.SePayOrderID = "", ""
			return n
		}(),
	} {
		if _, err := uc.ProcessSePayIPN(context.Background(), ipn); !errors.Is(err, ErrInvalidSePayIPN) {
			t.Fatalf("%s: err = %v, want ErrInvalidSePayIPN", name, err)
		}
	}
	if repo.order.Status != paymentdomain.OrderStatusPending || len(repo.outboxEvents) != 0 {
		t.Fatal("rejected IPN must not touch the order")
	}
}

func TestProcessSePayIPNIgnoresOtherNotifications(t *testing.T) {
	repo, _, uc := newSePayTestUsecase(t)
	ipn := paidIPN(repo.order.ID, "1000")
	ipn.NotificationType = "TRANSACTION_VOID"

	outcome, err := uc.ProcessSePayIPN(context.Background(), ipn)
	if err != nil || outcome != SePayOutcomeIgnored || repo.order.Status != paymentdomain.OrderStatusPending {
		t.Fatalf("outcome=%s err=%v status=%v", outcome, err, repo.order.Status)
	}
}

func TestGatewayNameDefaultsToVNPayAndFollowsGateway(t *testing.T) {
	if got := resolveGatewayName(fakeVNPayLikeGateway{}); got != paymentdomain.GatewayVNPay {
		t.Fatalf("default gateway name = %q", got)
	}
	if got := resolveGatewayName(&fakeSePayGateway{}); got != paymentdomain.GatewaySePay {
		t.Fatalf("sepay gateway name = %q", got)
	}
}

type fakeVNPayLikeGateway struct{}

func (fakeVNPayLikeGateway) GeneratePaymentURL(string, int64, string, string, int64, int64) string {
	return ""
}
func (fakeVNPayLikeGateway) VerifyChecksum(map[string][]string) bool { return true }

func TestGetSePayReturnSettlesFromRESTWhenIPNMissing(t *testing.T) {
	repo, gateway, uc := newSePayTestUsecase(t)
	gateway.remote = &SePayRemoteOrder{
		SePayOrderID: "NPSETVI001", OrderStatus: "CAPTURED", OrderAmount: "1000.00",
		TransactionID: "tx-1", TransactionStatus: "APPROVED", TransactionDate: "2026-12-18 10:15:30",
	}

	result, err := uc.GetSePayReturn(context.Background(), repo.order.ID)
	if err != nil {
		t.Fatalf("GetSePayReturn returned error: %v", err)
	}
	if result.PaymentStatus != "SUCCESS" || result.ResponseCode != "00" || result.GatewayTxnRef != "SEPAY-tx-1" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if len(gateway.lookups) != 1 || gateway.lookups[0] != paymentdomain.SePayInvoiceNumber(repo.order.ID) {
		t.Fatalf("unexpected lookups %v", gateway.lookups)
	}
	assertOnlyBookingConfirmOutbox(t, repo)

	// Đã chốt: lần gọi sau không hỏi SePay nữa.
	if _, err := uc.GetSePayReturn(context.Background(), repo.order.ID); err != nil || len(gateway.lookups) != 1 {
		t.Fatalf("settled order must not be looked up again: err=%v lookups=%d", err, len(gateway.lookups))
	}
}

func TestGetSePayReturnKeepsPendingWhenSePayHasNoPayment(t *testing.T) {
	for name, configure := range map[string]func(*fakeSePayGateway){
		"no order on sepay": func(g *fakeSePayGateway) {},
		"unpaid status":     func(g *fakeSePayGateway) { g.remote = &SePayRemoteOrder{OrderStatus: "PENDING", OrderAmount: "1000"} },
		"lookup error":      func(g *fakeSePayGateway) { g.remoteErr = errors.New("timeout") },
	} {
		t.Run(name, func(t *testing.T) {
			repo, gateway, uc := newSePayTestUsecase(t)
			configure(gateway)
			result, err := uc.GetSePayReturn(context.Background(), repo.order.ID)
			if err != nil || result.PaymentStatus != "PENDING" || result.ResponseCode != "" {
				t.Fatalf("result=%+v err=%v, want PENDING", result, err)
			}
			if len(repo.outboxEvents) != 0 {
				t.Fatal("pending order must not emit events")
			}
		})
	}
}

func TestGetSePayReturnHidesNonSePayOrders(t *testing.T) {
	repo, _, uc := newSePayTestUsecase(t)
	repo.order.Gateway = paymentdomain.GatewayVNPay
	if _, err := uc.GetSePayReturn(context.Background(), repo.order.ID); !errors.Is(err, ErrPaymentOrderNotFound) {
		t.Fatalf("err = %v, want ErrPaymentOrderNotFound", err)
	}
	if _, err := uc.GetSePayReturn(context.Background(), uuid.New()); !errors.Is(err, ErrPaymentOrderNotFound) {
		t.Fatalf("missing order err = %v", err)
	}
}
