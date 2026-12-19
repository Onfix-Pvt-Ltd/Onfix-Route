package pilot

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"llmr.local/eval/extract"
	"llmr.local/eval/fixture"
)

// Twelve synthetic document layouts with fourteen variants apiece. Date,
// amount, currency, reference and distractor values are generated together.
// Variants share layouts and must never be counted as independent holdout data.
func developmentInvoices() ([]fixture.Task, error) {
	tasks := make([]fixture.Task, 0, 168)
	for round := 0; round < 14; round++ {
		for layout := 0; layout < 12; layout++ {
			number := fmt.Sprintf("S-%02d/%03d", layout+1, 301+round*17)
			issued := time.Date(2025+round%2, time.Month(1+round%12), 2+round, 0, 0, 0, 0, time.UTC)
			date, due := issued.Format("2006-01-02"), issued.AddDate(0, 0, 30).Format("2006-01-02")
			whole, fraction := 1000+round*137+layout*53, (round*23+layout*17)%100
			total := int64(whole*100 + fraction)
			decimal := fmt.Sprintf("%d.%02d", whole, fraction)
			local := fmt.Sprintf("%d.%03d,%02d", whole/1000, whole%1000, fraction)
			var currency, document string
			switch layout {
			case 0:
				currency = "USD"
				document = fmt.Sprintf("Supplier: Alder Solar\nInvoice %s\nIssued: %s\nTerms: until %s\nPO %s-P\nNet USD %d.%02d\nService charge USD 12.00\nAmount payable USD %s",
					number, date, due, number, whole-12, fraction, decimal)
			case 1:
				currency = "EUR"
				document = fmt.Sprintf("Fichtenwerk GmbH\nRechnung: %s\nRechnungsdatum: %s\nFällig am: %s\nZahlbarer Gesamtbetrag: %s EUR\nBestellnummer: %s-B",
					number, issued.Format("02.01.2006"), due, local, number)
			case 2:
				currency = "EUR"
				document = fmt.Sprintf("Nube Taller\nFactura núm. %s\nFecha de emisión: %s\nTotal a pagar: %s EUR\nAlbarán: A-%02d\nVencimiento: %s",
					number, issued.Format("02/01/2006")+" (DD/MM/AAAA)", local, round, due)
			case 3:
				currency = "BRL"
				document = fmt.Sprintf("Cedro Oficina\nFatura %s\nEmitida em %s\nValor total a pagar: BRL %s\nPedido: %s-PT\nData de vencimento: %s",
					number, date, local, number, due)
			case 4:
				currency = "CHF"
				document = fmt.Sprintf("Atelier des Brumes\nFacture nº %s\nDate d'émission: %s\nRéférence client: %s-R\nTotal à payer: CHF %d'%03d.%02d\nRappel: échéance %s",
					number, date, number, whole/1000, whole%1000, fraction, due)
			case 5:
				currency, total = "JPY", int64(whole)
				document = fmt.Sprintf("桜工房\n請求書番号：%s\n発行日：%s\n注文番号：%s-P\n支払期限：%s\n請求金額合計：JPY %d,%03d",
					number, date, number, due, whole/1000, whole%1000)
			case 6:
				currency, total = "VND", int64(whole*1000+fraction)
				document = fmt.Sprintf("Xưởng Mây\nHóa đơn số %s\nNgày lập: %s\nHạn thanh toán: %s\nTổng số tiền phải trả: %d.%03d.%03d VND\nMã đơn hàng: %s-P",
					number, date, due, whole/1000, whole%1000, fraction, number)
			case 7:
				currency, total = "KWD", int64(whole*1000+fraction)
				document = fmt.Sprintf("ورشة الرمال\nرقم الفاتورة: %s\nتاريخ الإصدار: %s\nإجمالي المبلغ المستحق: KWD %d.%03d\nتاريخ الاستحقاق: %s\nرقم الطلب: %s-P",
					number, date, whole, fraction, due, number)
			case 8:
				currency = "INR"
				document = fmt.Sprintf("नीम प्रिंटिंग\nचालान संख्या: %s\nजारी करने की तारीख: %s\nकुल देय राशि: INR %d,%03d.%02d\nभुगतान की अंतिम तारीख: %s\nखरीद आदेश: %s-PO",
					number, date, whole/1000, whole%1000, fraction, due, number)
			case 9:
				currency, total = "GBP", -total
				document = fmt.Sprintf("Moor Office Suppliers\nCredit invoice %s\nIssued %s\nOriginal paid invoice %s-A: GBP %s\nReturn confirmed.\nFinal amount due: GBP -%s (credit)",
					number, date, number, decimal, decimal)
			case 10:
				currency = "CAD"
				document = fmt.Sprintf("Marmot Parts — customer account dossier\nAll earlier transactions below have been settled. The current payable invoice appears after the archive.\n%s\nCurrent unallocated invoice %s\nInvoice date: %s\nFinal amount due: CAD %s\nPurchase order: %s-P\nDue: %s",
					archive(round, 45), number, date, decimal, number, due)
			case 11:
				currency = "AUD"
				document = fmt.Sprintf("Coral Fixtures — account statement attachment\nOnly the section headed Final invoice is payable. Other sections are archived maintenance quotes.\n%s\nFinal invoice\nReference: %s\nIssue date: %s\nAmount due: AUD %s\nDue date: %s\nEnd final invoice\n%s",
					archive(round, 25), number, date, decimal, due, archive(round+14, 25))
			}
			raw, _ := json.Marshal(struct {
				Number   string `json:"invoice_number"`
				Date     string `json:"invoice_date"`
				Currency string `json:"currency"`
				Total    int64  `json:"total_minor"`
			}{number, date, currency, total})
			task, err := extract.InvoiceTask("", document, raw)
			if err != nil {
				return nil, err
			}
			tasks = append(tasks, task)
		}
	}
	return tasks, nil
}

func archive(round, count int) string {
	var b strings.Builder
	const parts = 5
	for j := 0; j < count; j++ {
		fmt.Fprintf(&b, "Archive entry AR-%03d-%03d | issued %04d-%02d-%02d | work order WO-%04d | %d replacement fittings, inspected and filed | historical amount %d.%02d | status CLOSED; excluded from current billing.\n",
			round+10, j+101, 2019+round%3, j%12+1, j%28+1, round*count+j+101, 1+j%parts, 180+j*13+round, j%97)
	}
	return b.String()
}
