package payment

import (
	"testing"

	"github.com/google/uuid"
)

func TestSePayInvoiceNumberRoundTrip(t *testing.T) {
	orderID := uuid.MustParse("1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d")
	invoice := SePayInvoiceNumber(orderID)

	if invoice != "1a2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d" {
		t.Fatalf("invoice = %q", invoice)
	}
	for _, value := range []string{invoice, invoice + "_1766030130"} {
		got, err := OrderIDFromSePayInvoice(value)
		if err != nil || got != orderID {
			t.Fatalf("OrderIDFromSePayInvoice(%q) = %s, %v", value, got, err)
		}
	}
}

func TestOrderIDFromSePayInvoiceRejectsForeignInvoices(t *testing.T) {
	for _, invoice := range []string{"", "INV_20231201_001", "1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d", "zz2b3c4d5e6f4a7b8c9d0e1f2a3b4c5d_1"} {
		if _, err := OrderIDFromSePayInvoice(invoice); err == nil {
			t.Fatalf("expected error for %q", invoice)
		}
	}
}
