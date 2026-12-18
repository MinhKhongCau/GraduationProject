package sepay

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	apppayment "payment-service/internal/application/payment"
)

var _ apppayment.SePayOrderLookup = (*Client)(nil)

func newLookupServer(t *testing.T, status int, body string) (*httptest.Server, *[]*http.Request) {
	t.Helper()
	var requests []*http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

func TestLookupSePayOrderCallsOrderDetailWithBasicAuth(t *testing.T) {
	server, requests := newLookupServer(t, http.StatusOK, `{"data":{"order_id":"NPSETVI001","order_status":"CAPTURED","order_amount":"350000.00",
		"transactions":[{"transaction_id":"tx-old","transaction_status":"DECLINED"},
		{"transaction_id":"tx-ok","transaction_status":"APPROVED","transaction_amount":350000,"transaction_date":"2026-12-18 10:15:30"}]}}`)
	client := NewClient(Config{MerchantID: "SP-TEST-1", SecretKey: "spsk_test_secret", APIURL: server.URL + "/v1/"})

	order, err := client.LookupSePayOrder(context.Background(), "1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d")
	if err != nil {
		t.Fatalf("LookupSePayOrder returned error: %v", err)
	}
	want := apppayment.SePayRemoteOrder{
		SePayOrderID: "NPSETVI001", OrderStatus: "CAPTURED", OrderAmount: "350000.00",
		TransactionID: "tx-ok", TransactionStatus: "APPROVED", TransactionAmount: "350000", TransactionDate: "2026-12-18 10:15:30",
	}
	if *order != want {
		t.Fatalf("order = %+v, want %+v", *order, want)
	}
	request := (*requests)[0]
	if request.Method != http.MethodGet || request.URL.Path != "/v1/order/detail/1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d" {
		t.Fatalf("unexpected request %s %s", request.Method, request.URL.Path)
	}
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("SP-TEST-1:spsk_test_secret"))
	if request.Header.Get("Authorization") != wantAuth {
		t.Fatalf("Authorization = %q", request.Header.Get("Authorization"))
	}
}

func TestLookupSePayOrderReadsAlternativeShapes(t *testing.T) {
	for name, body := range map[string]string{
		"root order with transaction object": `{"order_status":"CAPTURED","order_amount":1000,"transaction":{"transaction_id":"t1","transaction_status":"APPROVED"}}`,
		"nested order object":                `{"data":{"order":{"order_status":"CAPTURED","order_amount":"1000"},"transactions":[{"transaction_id":"t1"}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := newLookupServer(t, http.StatusOK, body)
			order, err := NewClient(Config{MerchantID: "m", SecretKey: "s", APIURL: server.URL}).LookupSePayOrder(context.Background(), "inv")
			if err != nil || order.OrderStatus != "CAPTURED" || order.OrderAmount != "1000" || order.TransactionID != "t1" {
				t.Fatalf("order=%+v err=%v", order, err)
			}
		})
	}
}

func TestLookupSePayOrderHandlesNotFoundAndErrors(t *testing.T) {
	// 404 là phản hồi thật của sandbox khi khách chưa chọn phương thức thanh toán.
	notFound, _ := newLookupServer(t, http.StatusNotFound, `{"status":404,"error":404,"messages":{"error":"Not Found"}}`)
	order, err := NewClient(Config{MerchantID: "m", SecretKey: "s", APIURL: notFound.URL}).LookupSePayOrder(context.Background(), "inv")
	if err != nil || order != nil {
		t.Fatalf("404: order=%+v err=%v, want nil,nil", order, err)
	}

	unauthorized, _ := newLookupServer(t, http.StatusUnauthorized, `{"error":"Unauthorized"}`)
	if _, err := NewClient(Config{MerchantID: "m", SecretKey: "s", APIURL: unauthorized.URL}).LookupSePayOrder(context.Background(), "inv"); err == nil {
		t.Fatal("expected error for HTTP 401")
	}
	if _, err := NewClient(Config{}).LookupSePayOrder(context.Background(), "inv"); err == nil {
		t.Fatal("expected error without credentials")
	}
}
