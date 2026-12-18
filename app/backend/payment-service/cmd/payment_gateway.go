package main

import (
	"fmt"
	"log"
	"strings"

	apppayment "payment-service/internal/application/payment"
	paymentdomain "payment-service/internal/domain/payment"
	"payment-service/internal/infrastructure/client/sepay"
	"payment-service/internal/infrastructure/client/vnpay"
	paymentHandler "payment-service/internal/infrastructure/http/handlers/payment"
)

// defaultPublicAPIURL là địa chỉ Kong mà trình duyệt gọi khi chạy local (giống NEXT_PUBLIC_API_URL).
const defaultPublicAPIURL = "http://localhost:8000/api/v1"

// paymentGatewaySetup là cổng thanh toán được chọn lúc khởi động (strategy theo env).
type paymentGatewaySetup struct {
	Gateway apppayment.PaymentGateway
	Name    string
	// SePayIPN khác nil khi dùng SePay và đã có SEPAY_IPN_SECRET_KEY.
	SePayIPN *paymentHandler.SePayIPNConfig
}

// selectPaymentGateway chọn cổng thanh toán từ biến môi trường:
//   - PAYMENT_PROVIDER (hoặc PAYMENT_GATEWAY) = vnpay | sepay: chọn tường minh.
//   - Không đặt: có đủ VNP_TMN_CODE + VNP_HASH_SECRET thì dùng VNPay (như cũ); không có VNPay mà
//     có SEPAY_MERCHANT_ID thì dùng SePay; còn lại giữ VNPay như trước.
//
// SePay cần SEPAY_MERCHANT_ID, SEPAY_SECRET_KEY; tuỳ chọn SEPAY_ENV (sandbox|production),
// SEPAY_CHECKOUT_URL, SEPAY_API_URL, SEPAY_PAYMENT_METHOD, SEPAY_IPN_SECRET_KEY, SEPAY_RETURN_URL (trang FE
// payment-result) và PAYMENT_PUBLIC_API_URL (URL Kong public, mặc định http://localhost:8000/api/v1).
func selectPaymentGateway(getenv func(string) string) (paymentGatewaySetup, error) {
	env := func(key string) string { return strings.TrimSpace(getenv(key)) }

	choice := strings.ToLower(env("PAYMENT_PROVIDER"))
	if choice == "" {
		choice = strings.ToLower(env("PAYMENT_GATEWAY"))
	}
	switch choice {
	case "":
		hasVNPay := env("VNP_TMN_CODE") != "" && env("VNP_HASH_SECRET") != ""
		if !hasVNPay && env("SEPAY_MERCHANT_ID") != "" {
			choice = "sepay"
		} else {
			choice = "vnpay"
		}
	case "vnpay", "sepay":
	default:
		return paymentGatewaySetup{}, fmt.Errorf("unsupported PAYMENT_PROVIDER %q (use vnpay or sepay)", choice)
	}

	if choice == "vnpay" {
		client := vnpay.NewVNPayClient(env("VNP_TMN_CODE"), env("VNP_HASH_SECRET"), env("VNP_PAYMENT_URL"), env("VNP_RETURN_URL"))
		return paymentGatewaySetup{Gateway: client, Name: paymentdomain.GatewayVNPay}, nil
	}

	var missing []string
	for _, key := range []string{"SEPAY_MERCHANT_ID", "SEPAY_SECRET_KEY"} {
		if env(key) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return paymentGatewaySetup{}, fmt.Errorf("SePay gateway requires %s", strings.Join(missing, ", "))
	}

	checkoutURL, apiURL := sepay.SandboxCheckoutURL, sepay.SandboxAPIURL
	switch strings.ToLower(env("SEPAY_ENV")) {
	case "", "sandbox":
	case "production", "live":
		checkoutURL, apiURL = sepay.ProductionCheckoutURL, sepay.ProductionAPIURL
	default:
		return paymentGatewaySetup{}, fmt.Errorf("unsupported SEPAY_ENV %q (use sandbox or production)", env("SEPAY_ENV"))
	}
	if value := env("SEPAY_CHECKOUT_URL"); value != "" {
		checkoutURL = value
	}
	if value := env("SEPAY_API_URL"); value != "" {
		apiURL = value
	}
	paymentMethod := strings.ToUpper(env("SEPAY_PAYMENT_METHOD"))
	switch paymentMethod {
	case "", "BANK_TRANSFER", "CARD", "NAPAS_BANK_TRANSFER":
	default:
		return paymentGatewaySetup{}, fmt.Errorf("unsupported SEPAY_PAYMENT_METHOD %q (use BANK_TRANSFER, CARD, or NAPAS_BANK_TRANSFER)", paymentMethod)
	}
	publicAPIURL := strings.TrimRight(env("PAYMENT_PUBLIC_API_URL"), "/")
	if publicAPIURL == "" {
		publicAPIURL = defaultPublicAPIURL
	}

	client := sepay.NewClient(sepay.Config{
		MerchantID:          env("SEPAY_MERCHANT_ID"),
		SecretKey:           env("SEPAY_SECRET_KEY"),
		PaymentMethod:       paymentMethod,
		CheckoutURL:         checkoutURL,
		CheckoutPageBaseURL: publicAPIURL + "/payments/sepay-checkout",
		APIURL:              apiURL,
		ReturnURL:           env("SEPAY_RETURN_URL"),
	})
	setup := paymentGatewaySetup{Gateway: client, Name: paymentdomain.GatewaySePay}
	if ipnSecret := env("SEPAY_IPN_SECRET_KEY"); ipnSecret != "" {
		setup.SePayIPN = &paymentHandler.SePayIPNConfig{SecretKey: ipnSecret}
	} else {
		log.Println("⚠️  SEPAY_IPN_SECRET_KEY is empty: /payments/sepay-ipn returns 503; SePay orders are settled only when the payment-result page polls /payments/sepay-return")
	}
	return setup, nil
}
