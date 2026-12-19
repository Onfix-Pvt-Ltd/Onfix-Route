// Package extract contains fictional invoice-extraction fixtures for offline
// routing and model-quality experiments. Every example is synthetic.
package extract

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"llmr.local/eval/fixture"
)

type invoice struct {
	InvoiceNumber string `json:"invoice_number"`
	InvoiceDate   string `json:"invoice_date"`
	Currency      string `json:"currency"`
	TotalMinor    int64  `json:"total_minor"`
}

const contract = "Return exactly one JSON object with keys invoice_number, invoice_date (YYYY-MM-DD), currency (ISO 4217), total_minor (final amount due in integer minor units)."

func prompt(document string) []fixture.Message {
	return []fixture.Message{{Role: "user", Content: "Extract the supplier invoice. " + contract + " Do not use the purchase order number or subtotal.\n\n" + document}}
}

func grade(expected invoice) func(string) error {
	return func(raw string) error {
		dec := json.NewDecoder(strings.NewReader(raw))
		var got invoice
		if err := dec.Decode(&got); err != nil {
			return errors.New("invalid JSON invoice")
		}
		// Decode into a token map as well to detect duplicate keys, which the
		// standard struct decoder otherwise silently accepts.
		check := json.NewDecoder(strings.NewReader(raw))
		check.UseNumber()
		tok, err := check.Token()
		if err != nil || tok != json.Delim('{') {
			return errors.New("expected one JSON object")
		}
		seen := map[string]bool{}
		for check.More() {
			keyTok, e := check.Token()
			if e != nil {
				return errors.New("invalid JSON invoice")
			}
			key, ok := keyTok.(string)
			if !ok || seen[key] {
				return errors.New("duplicate or invalid field")
			}
			seen[key] = true
			var value json.RawMessage
			if e = check.Decode(&value); e != nil || string(value) == "null" {
				return errors.New("invalid JSON invoice")
			}
		}
		if _, err = check.Token(); err != nil {
			return errors.New("invalid JSON invoice")
		}
		var extra any
		if err = check.Decode(&extra); err != io.EOF {
			return errors.New("expected one JSON object")
		}
		if len(seen) != 4 || !seen["invoice_number"] || !seen["invoice_date"] || !seen["currency"] || !seen["total_minor"] {
			return errors.New("missing or unexpected fields")
		}
		if got != expected {
			return errors.New("invoice fields do not match source")
		}
		return nil
	}
}

func makeTask(id, family, document string, answer invoice, wrong invoice) fixture.Task {
	good, _ := json.Marshal(answer)
	bad, _ := json.Marshal(wrong)
	return fixture.Task{ID: id, Family: family, Messages: prompt(document), Example: string(good), Wrong: string(bad), Grade: grade(answer)}
}

// Tasks returns twelve invoices, four difficult extraction/continuation cases,
// and two recovery cases. These fixtures contain no real personal data.
func Tasks() []fixture.Task {
	items := []fixture.Task{
		makeTask("invoice-01", "invoice", "Northwind Paper\nInvoice NW-1048\nDate: 2026-02-03\nPO: PO-7781\nSubtotal USD 120.00\nTax USD 9.60\nAmount due USD 129.60", invoice{"NW-1048", "2026-02-03", "USD", 12960}, invoice{"PO-7781", "2026-02-03", "USD", 12000}),
		makeTask("invoice-02", "invoice", "Cedar & Finch Ltd.\nTAX INVOICE CF/0091\nIssued 14 Mar 2026\nDue 13 Apr 2026\nEUR 84,50 payable\nReference: 0091-A", invoice{"CF/0091", "2026-03-14", "EUR", 8450}, invoice{"0091-A", "2026-04-13", "EUR", 8450}),
		makeTask("invoice-03", "invoice", "Blue Lantern Hosting\nInvoice #BLH-771\n2026/04/09\nTotal: GBP 1,204.07\nPrevious balance: GBP 18.00 (already paid)\nPO-1204", invoice{"BLH-771", "2026-04-09", "GBP", 120407}, invoice{"BLH-771", "2026-04-09", "GBP", 1800}),
		makeTask("invoice-04", "invoice", "Mori Office Supply\nInvoice: JP-2026-44\nDate 2026-05-22\nSubtotal JPY 5000\nDiscount JPY 500\nAmount due JPY 4500\nBank reference 5000", invoice{"JP-2026-44", "2026-05-22", "JPY", 4500}, invoice{"JP-2026-44", "2026-05-22", "JPY", 500000}),
		makeTask("invoice-05", "invoice", "Sunward Transit\nInvoice ST 6682\nDated 30 June 2026\nNet CAD 200.00\nHST CAD 26.00\nTotal CAD 226.00\nCustomer ID 22600", invoice{"ST 6682", "2026-06-30", "CAD", 22600}, invoice{"ST 6682", "2026-06-30", "CAD", 20000}),
		makeTask("invoice-06", "invoice", "Atelier Vale\nFacture AV-180\nDate d'émission: 2026-07-07\nTotal à payer: CHF 71.35\nÉchéance: 2026-08-06\nTVA included", invoice{"AV-180", "2026-07-07", "CHF", 7135}, invoice{"AV-180", "2026-08-06", "CHF", 7135}),
		makeTask("invoice-07", "invoice", "Pinecone Analytics\nInvoice PC-3009\nInvoice date: 2026-08-12\nBalance due: AUD 0.00\nPaid in full\nOrder PC-3010", invoice{"PC-3009", "2026-08-12", "AUD", 0}, invoice{"PC-3010", "2026-08-12", "AUD", 0}),
		makeTask("invoice-08", "invoice", "Kestrel Foods\nInvoice KF-55\nDate 2026-09-01\nAmount due: SEK 1 234,50\nTax already included\nDelivery note KF-54", invoice{"KF-55", "2026-09-01", "SEK", 123450}, invoice{"KF-55", "2026-09-01", "SEK", 12345}),
		makeTask("invoice-09", "invoice", "Red Oak Design\nInvoice RO-881\nIssued 2026-10-03\nTotal due USD 42.19\nEarlier estimate: USD 420.19 (superseded)\nPO RO-881-P", invoice{"RO-881", "2026-10-03", "USD", 4219}, invoice{"RO-881", "2026-10-03", "USD", 42019}),
		makeTask("invoice-10", "invoice", "Cloudbreak Networks\nInvoice CN-2026-010\nDate: 2026-10-18\nAmount due: NZD 1,000.00\nTax: NZD 130.43\nSubtotal: NZD 869.57", invoice{"CN-2026-010", "2026-10-18", "NZD", 100000}, invoice{"CN-2026-010", "2026-10-18", "NZD", 86957}),
		makeTask("invoice-11", "invoice", "Harbor Medical Supplies\nCredit invoice HM-C7\nDate 2026-11-02\nAmount due: USD -15.25 (credit)\nOriginal invoice HM-442\nDo not use original amount USD 152.50", invoice{"HM-C7", "2026-11-02", "USD", -1525}, invoice{"HM-442", "2026-11-02", "USD", 15250}),
		makeTask("invoice-12", "invoice", "Juniper Learning\nInvoice JL-720\nDate: 2026-11-19\nDue now: USD 88.00\nOptional renewal next year: USD 88.00\nReceipt R-720", invoice{"JL-720", "2026-11-19", "USD", 8800}, invoice{"R-720", "2026-11-19", "USD", 8800}),
	}

	paraphrase := makeTask("edge-01", "challenge", "", invoice{"MM-4", "2026-09-05", "USD", 607}, invoice{"MM-40", "2026-09-05", "USD", 607})
	paraphrase.Messages[0].Content = "Find the bill identifier, date issued, currency and unpaid balance. " + contract + "\n\nMoss & Main / document MM-4\nIssued September 5, 2026\nBalance to pay: USD 6.07\nPurchase order: MM-40"
	continuation := makeTask("edge-03", "challenge", "", invoice{"QZ-90", "2026-12-02", "EUR", 2240}, invoice{"QZ-90", "2026-12-02", "EUR", 2400})
	continuation.Messages = []fixture.Message{{Role: "user", Content: "Here is the invoice. " + contract + " Extract the requested fields, but wait for my next message before returning JSON.\n\nQuill Zone\nInvoice QZ-90\nIssued 2026-12-02\nEUR 22.40 due"}, {Role: "assistant", Content: "I have the invoice details and will wait."}, {Role: "user", Content: "Now return the exact JSON with invoice number, invoice date, ISO currency, and amount due in minor units."}}
	continuation2 := makeTask("edge-04", "challenge", "", invoice{"AL-3", "2026-12-10", "GBP", 9500}, invoice{"AL-3", "2026-12-10", "GBP", 9000})
	continuation2.Messages = []fixture.Message{{Role: "user", Content: "I'll send the bill in my next message. " + contract + " Please hold your answer."}, {Role: "assistant", Content: "Understood."}, {Role: "user", Content: "Invoice from Amber Line: AL-3, date 2026-12-10. Total due GBP 95.00. Reference AL-30. Please now return the required JSON fields."}}
	missing := fixture.Task{ID: "edge-05", Family: "recovery", Fault: "missing_tool", RequiredTool: "decode_image",
		Messages: []fixture.Message{{Role: "user", Content: "Read the attached invoice with the required image-decoding tool. " + contract}}}
	outage := fixture.Task{ID: "edge-06", Family: "recovery", Fault: "outage", Messages: prompt("Invoice GG-2. Issued 2026-11-01. Total due USD 53.01.")}
	second := makeTask("edge-02", "challenge", "", invoice{"RIV-18", "2026-10-21", "USD", 1000}, invoice{"RIV-17", "2026-10-21", "USD", 1200})
	second.Messages[0].Content = "Which document is being billed now, and what do I owe? " + contract + "\n\nInvoice dated 2026-10-21. Supplier bill no. RIV-18. Amount payable USD 10.00. Prior invoice RIV-17 was USD 12.00."
	items = append(items, paraphrase, second, continuation, continuation2, missing, outage)
	if len(items) != 18 {
		panic(fmt.Sprintf("extract fixture count = %d", len(items)))
	}
	return items
}
