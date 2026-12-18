package main

import (
	"strings"
	"testing"

	apppayment "payment-service/internal/application/payment"
	"payment-service/internal/infrastructure/client/sepay"

	"github.com/google/uuid"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func withSePay(extra map[string]string) map[string]string {
	env := map[string]string{
		"SEPAY_MERCHANT_ID":    "SP-TEST-1",
		"SEPAY_SECRET_KEY":     "spsk_test_secret",
		"SEPAY_IPN_SECRET_KEY": "ipn-secret",
	}
	for key, value := range extra {
		env[key] = value
	}
	return env
}

func TestSelectPaymentGatewayKeepsVNPayWhenConfiguredAndNotForced(t *testing.T) {
	setup, err := selectPaymentGateway(envMap(withSePay(map[string]string{"VNP_TMN_CODE": "TMN", "VNP_HASH_SECRET": "hash"})))
	if err != nil || setup.Name != "VNPAY" || setup.SePayIPN != nil {
		t.Fatalf("setup=%+v err=%v, want VNPAY", setup, err)
	}
}

func TestSelectPaymentGatewayHonoursPaymentProvider(t *testing.T) {
	setup, err := selectPaymentGateway(envMap(withSePay(map[string]string{
		"PAYMENT_PROVIDER": "sepay", "SEPAY_ENV": "sandbox", "VNP_TMN_CODE": "TMN", "VNP_HASH_SECRET": "hash",
	})))
	if err != nil || setup.Name != "SEPAY" {
		t.Fatalf("setup=%+v err=%v, want SEPAY", setup, err)
	}
	if setup.SePayIPN == nil || setup.SePayIPN.SecretKey != "ipn-secret" {
		t.Fatalf("unexpected IPN config: %+v", setup.SePayIPN)
	}
	if url := setup.Gateway.GeneratePaymentURL("abc", 1, "", "", 0, 0); url != "http://localhost:8000/api/v1/payments/sepay-checkout/abc" {
		t.Fatalf("payment url = %q", url)
	}
}

func TestSelectPaymentGatewayFallsBackToSePayWithoutVNPay(t *testing.T) {
	setup, err := selectPaymentGateway(envMap(withSePay(map[string]string{"PAYMENT_PUBLIC_API_URL": "https://api.example.com/api/v1/"})))
	if err != nil || setup.Name != "SEPAY" {
		t.Fatalf("setup=%+v err=%v, want SEPAY", setup, err)
	}
	if url := setup.Gateway.GeneratePaymentURL("abc", 1, "", "", 0, 0); url != "https://api.example.com/api/v1/payments/sepay-checkout/abc" {
		t.Fatalf("payment url = %q", url)
	}
}

func TestSelectPaymentGatewayChoosesCheckoutURLFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{}, sepay.SandboxCheckoutURL},
		{map[string]string{"SEPAY_ENV": "production"}, sepay.ProductionCheckoutURL},
		{map[string]string{"SEPAY_ENV": "production", "SEPAY_CHECKOUT_URL": "https://custom/init"}, "https://custom/init"},
	} {
		setup, err := selectPaymentGateway(envMap(withSePay(tc.env)))
		if err != nil {
			t.Fatal(err)
		}
		client := setup.Gateway.(*sepay.Client)
		form, err := client.CheckoutForm(checkoutOrderForTest())
		if err != nil || form.Action != tc.want {
			t.Fatalf("env %v: action=%v err=%v, want %s", tc.env, form, err, tc.want)
		}
	}
}

func TestSelectPaymentGatewayWithoutIPNSecretStillStarts(t *testing.T) {
	env := withSePay(nil)
	delete(env, "SEPAY_IPN_SECRET_KEY")
	setup, err := selectPaymentGateway(envMap(env))
	if err != nil || setup.Name != "SEPAY" || setup.SePayIPN != nil {
		t.Fatalf("setup=%+v err=%v", setup, err)
	}
}

func TestSelectPaymentGatewayDefaultsToVNPayWithNothingConfigured(t *testing.T) {
	setup, err := selectPaymentGateway(envMap(nil))
	if err != nil || setup.Name != "VNPAY" {
		t.Fatalf("setup=%+v err=%v, want legacy VNPAY default", setup, err)
	}
}

func TestSelectPaymentGatewayRejectsIncompleteOrUnknownConfig(t *testing.T) {
	_, err := selectPaymentGateway(envMap(map[string]string{"PAYMENT_PROVIDER": "sepay", "SEPAY_MERCHANT_ID": "SP"}))
	if err == nil || !strings.Contains(err.Error(), "SEPAY_SECRET_KEY") {
		t.Fatalf("err=%v, want missing SEPAY_SECRET_KEY", err)
	}
	if _, err := selectPaymentGateway(envMap(map[string]string{"PAYMENT_PROVIDER": "momo"})); err == nil {
		t.Fatal("expected unsupported provider error")
	}
	if _, err := selectPaymentGateway(envMap(withSePay(map[string]string{"SEPAY_ENV": "staging"}))); err == nil {
		t.Fatal("expected unsupported SEPAY_ENV error")
	}
}

func checkoutOrderForTest() apppayment.CheckoutOrder {
	return apppayment.CheckoutOrder{OrderID: uuid.New(), Amount: 1000, Description: "test"}
}
