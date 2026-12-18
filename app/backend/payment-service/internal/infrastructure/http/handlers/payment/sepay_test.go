package payment

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apppayment "payment-service/internal/application/payment"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type fakeSePayUsecase struct {
	fakeCreateOrderUsecase
	form     *apppayment.CheckoutForm
	formErr  error
	outcome  apppayment.SePayOutcome
	ipnErr   error
	ipns     []apppayment.SePayIPN
	formReqs []uuid.UUID

	returnResult *apppayment.PaymentReturnResult
	returnErr    error
}

func (f *fakeSePayUsecase) BuildCheckoutForm(ctx context.Context, orderID uuid.UUID) (*apppayment.CheckoutForm, error) {
	f.formReqs = append(f.formReqs, orderID)
	return f.form, f.formErr
}

func (f *fakeSePayUsecase) GetSePayReturn(ctx context.Context, orderID uuid.UUID) (*apppayment.PaymentReturnResult, error) {
	f.formReqs = append(f.formReqs, orderID)
	return f.returnResult, f.returnErr
}

func (f *fakeSePayUsecase) ProcessSePayIPN(ctx context.Context, notification apppayment.SePayIPN) (apppayment.SePayOutcome, error) {
	f.ipns = append(f.ipns, notification)
	return f.outcome, f.ipnErr
}

const sePayIPNBody = `{"timestamp":1757058220,"notification_type":"ORDER_PAID",
"order":{"id":"e2c1","order_id":"NPSETVI00101000042R","order_status":"CAPTURED","order_currency":"VND","order_amount":"350000.00","order_invoice_number":"1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d_1766030130","custom_data":[]},
"transaction":{"id":"384c","payment_method":"CARD","transaction_id":"68ba94ac80123","transaction_type":"PAYMENT","transaction_date":"2026-12-18 10:15:30","transaction_status":"APPROVED","transaction_amount":350000,"transaction_currency":"VND"},
"customer":{"id":"c1","customer_id":"CUST_001"}}`

func serveSePay(handler *Handler, method, path, secret, body string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/api/v1/payments/sepay-checkout/:id", handler.HandleSePayCheckout)
	router.POST("/api/v1/payments/sepay-ipn", handler.HandleSePayIPN)
	router.GET("/api/v1/payments/sepay-return", handler.HandleSePayReturn)
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if secret != "" {
		request.Header.Set("X-Secret-Key", secret)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestSePayCheckoutRendersAutoSubmitForm(t *testing.T) {
	usecase := &fakeSePayUsecase{form: &apppayment.CheckoutForm{
		Action: "https://pay-sandbox.sepay.vn/v1/checkout/init",
		Fields: []apppayment.FormField{{Name: "order_amount", Value: "350000"}, {Name: "signature", Value: `a+b/"<x>`}},
	}}
	orderID := uuid.New()

	response := serveSePay(NewHandler(usecase), http.MethodGet, "/api/v1/payments/sepay-checkout/"+orderID.String(), "", "")

	body := response.Body.String()
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status=%d content-type=%s", response.Code, response.Header().Get("Content-Type"))
	}
	for _, fragment := range []string{
		`action="https://pay-sandbox.sepay.vn/v1/checkout/init"`,
		`name="order_amount" value="350000"`,
		`name="signature" value="a&#43;b/&#34;&lt;x&gt;"`,
		`.submit()`,
	} {
		if !strings.Contains(body, fragment) {
			t.Fatalf("page missing %q:\n%s", fragment, body)
		}
	}
	if len(usecase.formReqs) != 1 || usecase.formReqs[0] != orderID {
		t.Fatalf("unexpected form requests %v", usecase.formReqs)
	}
}

func TestSePayCheckoutMapsErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
	}{
		{apppayment.ErrPaymentOrderNotFound, http.StatusNotFound},
		{apppayment.ErrPaymentOrderNotPayable, http.StatusConflict},
		{apppayment.ErrCheckoutFormUnsupported, http.StatusServiceUnavailable},
		{errors.New("boom"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		response := serveSePay(NewHandler(&fakeSePayUsecase{formErr: tt.err}), http.MethodGet, "/api/v1/payments/sepay-checkout/"+uuid.NewString(), "", "")
		if response.Code != tt.status {
			t.Fatalf("%v: status=%d, want %d", tt.err, response.Code, tt.status)
		}
	}
	if response := serveSePay(NewHandler(&fakeSePayUsecase{}), http.MethodGet, "/api/v1/payments/sepay-checkout/not-a-uuid", "", ""); response.Code != http.StatusNotFound {
		t.Fatalf("bad id status=%d", response.Code)
	}
}

func TestSePayIPNSettlesWithValidSecret(t *testing.T) {
	usecase := &fakeSePayUsecase{outcome: apppayment.SePayOutcomeSettled}
	handler := NewHandler(usecase).WithSePayIPN(SePayIPNConfig{SecretKey: "ipn-secret"})

	response := serveSePay(handler, http.MethodPost, "/api/v1/payments/sepay-ipn", "ipn-secret", sePayIPNBody)

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"success":true`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	got := usecase.ipns[0]
	if got.NotificationType != "ORDER_PAID" || got.InvoiceNumber != "1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d_1766030130" ||
		got.OrderAmount != "350000.00" || got.TransactionAmount != "350000" || got.TransactionID != "68ba94ac80123" ||
		got.TransactionStatus != "APPROVED" || got.SePayOrderID != "NPSETVI00101000042R" {
		t.Fatalf("unexpected ipn: %+v", got)
	}
}

func TestSePayIPNRejectsWrongSecretAndMissingConfig(t *testing.T) {
	usecase := &fakeSePayUsecase{outcome: apppayment.SePayOutcomeSettled}
	handler := NewHandler(usecase).WithSePayIPN(SePayIPNConfig{SecretKey: "ipn-secret"})
	for _, secret := range []string{"", "wrong"} {
		if response := serveSePay(handler, http.MethodPost, "/api/v1/payments/sepay-ipn", secret, sePayIPNBody); response.Code != http.StatusUnauthorized {
			t.Fatalf("secret %q: status=%d, want 401", secret, response.Code)
		}
	}
	if len(usecase.ipns) != 0 {
		t.Fatal("unauthenticated IPN must not reach the usecase")
	}

	notConfigured := NewHandler(usecase).WithSePayIPN(SePayIPNConfig{})
	if response := serveSePay(notConfigured, http.MethodPost, "/api/v1/payments/sepay-ipn", "", sePayIPNBody); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("not configured: status=%d, want 503", response.Code)
	}
}

func TestSePayIPNMapsErrors(t *testing.T) {
	tests := []struct {
		err    error
		status int
	}{
		{apppayment.ErrInvalidSePayIPN, http.StatusBadRequest},
		{errors.New("amount mismatch"), http.StatusBadRequest},
		{errors.New("record not found"), http.StatusNotFound},
		{errors.New("connection refused"), http.StatusInternalServerError},
	}
	for _, tt := range tests {
		handler := NewHandler(&fakeSePayUsecase{ipnErr: tt.err}).WithSePayIPN(SePayIPNConfig{SecretKey: "s"})
		response := serveSePay(handler, http.MethodPost, "/api/v1/payments/sepay-ipn", "s", sePayIPNBody)
		if response.Code != tt.status || !strings.Contains(response.Body.String(), `"success":false`) {
			t.Fatalf("%v: status=%d body=%s", tt.err, response.Code, response.Body.String())
		}
	}
	handler := NewHandler(&fakeSePayUsecase{}).WithSePayIPN(SePayIPNConfig{SecretKey: "s"})
	if response := serveSePay(handler, http.MethodPost, "/api/v1/payments/sepay-ipn", "s", "{bad"); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed body status=%d", response.Code)
	}
}

func TestSePayReturnReportsStatus(t *testing.T) {
	orderID := uuid.New()
	usecase := &fakeSePayUsecase{returnResult: &apppayment.PaymentReturnResult{OrderID: orderID.String(), PaymentStatus: "SUCCESS", ResponseCode: "00"}}

	response := serveSePay(NewHandler(usecase), http.MethodGet, "/api/v1/payments/sepay-return?order_id="+orderID.String(), "", "")

	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"payment_status":"SUCCESS"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if len(usecase.formReqs) != 1 || usecase.formReqs[0] != orderID {
		t.Fatalf("unexpected lookups %v", usecase.formReqs)
	}
	for path, want := range map[string]int{
		"/api/v1/payments/sepay-return":                              http.StatusNotFound,
		"/api/v1/payments/sepay-return?order_id=abc":                 http.StatusNotFound,
		"/api/v1/payments/sepay-return?order_id=" + orderID.String(): http.StatusNotFound,
	} {
		notFound := &fakeSePayUsecase{returnErr: apppayment.ErrPaymentOrderNotFound}
		if response := serveSePay(NewHandler(notFound), http.MethodGet, path, "", ""); response.Code != want {
			t.Fatalf("%s: status=%d, want %d", path, response.Code, want)
		}
	}
}
