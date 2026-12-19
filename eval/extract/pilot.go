package extract

import (
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"llmr.local/eval/fixture"
)

// InvoicePrompt exposes the same extraction contract used by the screen.
func InvoicePrompt(document string) string {
	return prompt(document)[0].Content
}

// InvoiceTask builds a fixture from a handwritten or synthetic answer.
// The answer is validated with the same strict grader as the original screen.
func InvoiceTask(id, document string, raw json.RawMessage) (fixture.Task, error) {
	var answer invoice
	if !utf8.Valid(raw) || json.Unmarshal(raw, &answer) != nil || grade(answer)(string(raw)) != nil {
		return fixture.Task{}, errors.New("invalid invoice answer")
	}
	if strings.TrimSpace(answer.InvoiceNumber) == "" || answer.InvoiceNumber != strings.TrimSpace(answer.InvoiceNumber) ||
		strings.ContainsFunc(answer.InvoiceNumber, unicode.IsControl) {
		return fixture.Task{}, errors.New("invalid invoice number")
	}
	date, err := time.Parse("2006-01-02", answer.InvoiceDate)
	if err != nil || date.Year() < 1 || date.Format("2006-01-02") != answer.InvoiceDate {
		return fixture.Task{}, errors.New("invalid invoice date")
	}
	if !validCurrency(answer.Currency) {
		return fixture.Task{}, errors.New("invalid invoice currency")
	}
	if !utf8.ValidString(document) || strings.TrimSpace(document) == "" {
		return fixture.Task{}, errors.New("invalid invoice document")
	}
	wrong := answer
	// Avoid overflowing even if the hidden amount is at an integer boundary.
	if wrong.TotalMinor == 0 {
		wrong.TotalMinor = 1
	} else {
		wrong.TotalMinor = 0
	}
	return makeTask(id, "invoice", document, answer, wrong), nil
}

// ISO 4217 billing currencies (including circulating funds and legacy
// currencies that can occur on historical invoices).
func validCurrency(code string) bool {
	const currencies = " AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BOV BRL BSD BTN BWP BYN BYR BZD CAD CDF CHE CHF CHW CLF CLP CNY COP COU CRC CUC CUP CVE CZK DJF DKK DOP DZD EGP ERN ETB EUR FJD FKP GBP GEL GHS GIP GMD GNF GTQ GYD HKD HNL HTG HUF IDR ILS INR IQD IRR ISK JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL MGA MKD MMK MNT MOP MRU MRO MUR MVR MWK MXN MXV MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SLL SOS SRD SSP STN STD SVC SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD USN UYI UYU UYW UZS VED VES VND VUV WST XAF XCD XCG XOF XPF YER ZAR ZMW ZWG ZWL "
	return len(code) == 3 && strings.Contains(currencies, " "+code+" ")
}
