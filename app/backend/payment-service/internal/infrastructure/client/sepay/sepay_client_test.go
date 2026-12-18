package sepay

import (
	"net/url"
	"strings"
	"testing"

	apppayment "payment-service/internal/application/payment"

	"github.com/google/uuid"
)

var (
	_ apppayment.PaymentGateway      = (*Client)(nil)
	_ apppayment.GatewayNamer        = (*Client)(nil)
	_ apppayment.CheckoutFormGateway = (*Client)(nil)
)

func TestSignMatchesSePayReferenceAlgorithm(t *testing.T) {
	// Giá trị kỳ vọng tính độc lập bằng công thức PHP trong tài liệu SePay:
	// base64_encode(hash_hmac('sha256', implode(',', $signed), $secretKey, true)).
	values := map[string]string{
		"order_amount":         "100000",
		"merchant":             "MERCHANT_123",
		"currency":             "VND",
		"operation":            "PURCHASE",
		"order_description":    "Payment for order 12345",
		"order_invoice_number": "INV_20231201_001",
		"customer_id":          "",
		"payment_method":       "0",
		"success_url":          "https://example.com/success",
		"lang":                 "vi",
	}
	if got := Sign(values, "spsk_test_secret"); got != "gtiqMooSurDz8G/lhyYZoi7V3BcTQO/aReTUClAXt58=" {
		t.Fatalf("Sign = %q", got)
	}
}

func TestCheckoutFormBuildsSignedSePayForm(t *testing.T) {
	client := NewClient(Config{
		MerchantID:          "SP-TEST-1",
		SecretKey:           "spsk_test_secret",
		PaymentMethod:       "BANK_TRANSFER",
		CheckoutPageBaseURL: "http://localhost:8000/api/v1/payments/sepay-checkout/",
		ReturnURL:           "https://app.example.com/payment-result",
	})
	orderID := uuid.MustParse("1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d")

	form, err := client.CheckoutForm(apppayment.CheckoutOrder{
		OrderID: orderID, Amount: 350000, Description: "Thanh toan MindCare",
	})
	if err != nil {
		t.Fatalf("CheckoutForm returned error: %v", err)
	}
	if form.Action != SandboxCheckoutURL {
		t.Fatalf("action = %q, want sandbox checkout", form.Action)
	}
	got := map[string]string{}
	var order []string
	for _, field := range form.Fields {
		got[field.Name] = field.Value
		order = append(order, field.Name)
	}
	want := map[string]string{
		"order_amount": "350000", "merchant": "SP-TEST-1", "currency": "VND", "operation": "PURCHASE",
		"order_description":    "Thanh toan MindCare",
		"order_invoice_number": "1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d",
		"payment_method":       "BANK_TRANSFER",
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("field %s = %q, want %q", key, got[key], value)
		}
	}
	for field, result := range map[string]string{"success_url": "success", "error_url": "error", "cancel_url": "cancel"} {
		parsed, err := url.Parse(got[field])
		query := parsed.Query()
		if err != nil || parsed.Host != "app.example.com" || query.Get("order_id") != orderID.String() ||
			query.Get("gateway") != "SEPAY" || query.Get("sepay_result") != result {
			t.Fatalf("%s = %q", field, got[field])
		}
	}
	withoutReturn, _ := NewClient(Config{MerchantID: "m", SecretKey: "s"}).CheckoutForm(apppayment.CheckoutOrder{OrderID: orderID, Amount: 1})
	for _, field := range withoutReturn.Fields {
		if field.Name == "payment_method" {
			t.Fatal("payment method must be omitted when it is not configured")
		}
		if strings.HasSuffix(field.Name, "_url") {
			t.Fatalf("return urls must be omitted when ReturnURL is empty, got %s", field.Name)
		}
	}
	if order[len(order)-1] != "signature" || got["signature"] != Sign(got, "spsk_test_secret") {
		t.Fatalf("signature missing or wrong: %v", order)
	}

	if paymentURL := client.GeneratePaymentURL(orderID.String(), 350000, "", "", 0, 0); paymentURL != "http://localhost:8000/api/v1/payments/sepay-checkout/"+orderID.String() {
		t.Fatalf("payment url = %q", paymentURL)
	}
}

func TestCheckoutFormRequiresCredentials(t *testing.T) {
	if _, err := NewClient(Config{}).CheckoutForm(apppayment.CheckoutOrder{OrderID: uuid.New(), Amount: 1}); err == nil {
		t.Fatal("expected error without merchant credentials")
	}
	if NewClient(Config{}).VerifyChecksum(map[string][]string{"vnp_SecureHash": {"x"}}) {
		t.Fatal("SePay client must never accept VNPay checksums")
	}
}
