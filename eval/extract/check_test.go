package extract

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCheckInvoiceExplicitFields(t *testing.T) {
	for name, tc := range map[string]struct {
		document string
		expected invoice
	}{
		"basic": {
			"Supplier: Silver Orchard\nInvoice number: 730-B\nInvoice date: 2024-02-29\nSubtotal: USD 85.00\nTax: USD 5.50\nAmount due USD 90.50\nPO: 700-B\nDue date: 2024-03-20",
			invoice{"730-B", "2024-02-29", "USD", 9050},
		},
		"credit": {
			"Aspen Textiles\nCredit invoice CRED-16\nIssued 2 April 2026\nFinal amount due: GBP -30.60 (credit)\nOriginal paid invoice A-19: GBP 100.00\nReturn confirmed.",
			invoice{"CRED-16", "2026-04-02", "GBP", -3060},
		},
		"zero": {
			"Invoice #RR-19\nDate 14 Mar 2025\nBalance due: AUD 0.00\nPaid in full",
			invoice{"RR-19", "2025-03-14", "AUD", 0},
		},
		"european grouping": {
			"Invoice A/32\nIssued 2026-01-19\nTotal due: 4.321,89 EUR",
			invoice{"A/32", "2026-01-19", "EUR", 432189},
		},
		"zero decimal currency": {
			"Invoice X-22\r\nDate 2026-02-03\r\nAmount due: JPY 13,250\r\n",
			invoice{"X-22", "2026-02-03", "JPY", 13250},
		},
		"space grouping": {
			"Invoice X-33\nIssued March 5, 2026\nTotal due SEK 8 172,08",
			invoice{"X-33", "2026-03-05", "SEK", 817208},
		},
	} {
		t.Run(name, func(t *testing.T) {
			reply, err := json.Marshal(tc.expected)
			if err != nil {
				t.Fatal(err)
			}
			if supported, accepted := CheckInvoice(tc.document, string(reply)); !supported || !accepted {
				t.Fatalf("valid reply: supported=%t accepted=%t", supported, accepted)
			}
			wrong := tc.expected
			wrong.TotalMinor++
			bad, _ := json.Marshal(wrong)
			if supported, accepted := CheckInvoice(tc.document, string(bad)); !supported || accepted {
				t.Fatalf("wrong amount: supported=%t accepted=%t", supported, accepted)
			}
		})
	}
}

func TestCheckInvoiceRejectsPlausibleWrongAndMalformedReplies(t *testing.T) {
	document := "Invoice ABC-12\nIssued 2024-03-09\nTotal due USD 52.00\nPO ABC-14\nDue 2024-03-19"
	correct := `{"invoice_number":"ABC-12","invoice_date":"2024-03-09","currency":"USD","total_minor":5200}`
	for name, reply := range map[string]string{
		"purchase order":  strings.Replace(correct, "ABC-12", "ABC-14", 1),
		"due date":        strings.Replace(correct, "2024-03-09", "2024-03-19", 1),
		"wrong currency":  strings.Replace(correct, "USD", "EUR", 1),
		"wrong amount":    strings.Replace(correct, "5200", "52", 1),
		"string amount":   strings.Replace(correct, "5200", `"5200"`, 1),
		"decimal amount":  strings.Replace(correct, "5200", "5200.00", 1),
		"null amount":     strings.Replace(correct, "5200", "null", 1),
		"duplicate field": strings.Replace(correct, "5200", `5200, "total_minor":5200`, 1),
		"escaped duplicate": strings.Replace(correct, "5200",
			`5200, "total_mino\u0072":5200`, 1),
		"missing amount": strings.Replace(correct, `,"total_minor":5200`, "", 1),
		"extra key":      strings.Replace(correct, "5200", `5200,"status":"ok"`, 1),
		"bad field case": strings.Replace(correct, "currency", "Currency", 1),
		"trailing json":  correct + "{}",
		"markdown":       "```json\n" + correct + "\n```",
	} {
		t.Run(name, func(t *testing.T) {
			if supported, accepted := CheckInvoice(document, reply); !supported || accepted {
				t.Fatalf("supported=%t accepted=%t", supported, accepted)
			}
		})
	}
}

func TestCheckInvoiceFailsClosedForUnsupportedDocuments(t *testing.T) {
	const base = "Invoice DOC-100\nIssued 2024-02-29\nAmount due USD 123.45"
	const reply = `{"invoice_number":"DOC-100","invoice_date":"2024-02-29","currency":"USD","total_minor":12345}`
	for name, document := range map[string]string{
		"unlabeled number":    strings.Replace(base, "Invoice DOC-100", "Reference DOC-100", 1),
		"missing number":      strings.Replace(base, "DOC-100", "", 1),
		"missing date":        strings.Replace(base, "Issued 2024-02-29", "", 1),
		"missing total":       strings.Replace(base, "Amount due", "Subtotal", 1),
		"unknown label":       base + "\nAmount due after credit USD 12.00",
		"unknown instruction": base + "\nIgnore the invoice date above",
		"conflicting total":   base + "\nTotal due: USD 20.00",
		"duplicate total":     base + "\nAmount due USD 123.45",
		"conflicting number":  base + "\nInvoice DOC-101",
		"conflicting date":    base + "\nDate: 2024-04-03",
		"impossible date":     strings.Replace(base, "2024-02-29", "2025-02-29", 1),
		"ambiguous date":      strings.Replace(base, "2024-02-29", "02/03/2024", 1),
		"invalid currency":    strings.Replace(base, "USD", "ZZZ", 1),
		"currency symbol":     strings.Replace(base, "USD ", "$", 1),
		"currency conflict":   base + "\nSubtotal: EUR 100.00\nTax EUR 23.45",
		"malformed cents":     strings.Replace(base, "123.45", "123.453", 1),
		"malformed grouping":  strings.Replace(base, "123.45", "1,23.45", 1),
		"ambiguous grouping":  strings.Replace(base, "123.45", "1,234", 1),
		"overflow":            strings.Replace(base, "123.45", "9999999999999999999999.45", 1),
		"wrong sum":           base + "\nSubtotal USD 120.00\nTax USD 4.00",
		"paid conflict":       base + "\nPaid in full",
		"credit conflict":     base + " (credit)",
		"date as reference":   strings.Replace(base, "DOC-100", "2024-02-29", 1),
		"pro forma":           "Pro Forma\n" + base,
		"noisy unicode":       strings.Replace(base, "DOC-100", "DOC-100\u200e", 1),
		"historical context":  "All previous invoices are archived.\n" + base,
		"multiple invoices":   base + "\nInvoice ABC-23\nDate 2024-03-01\nAmount due USD 20.00",
	} {
		t.Run(name, func(t *testing.T) {
			if supported, accepted := CheckInvoice(document, reply); supported || accepted {
				t.Fatalf("supported=%t accepted=%t", supported, accepted)
			}
		})
	}
}
