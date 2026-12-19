package extract

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	checkReference = regexp.MustCompile(`^[A-Za-z0-9]+(?:[-/._][A-Za-z0-9]+)*(?: [A-Za-z0-9]+(?:[-/._][A-Za-z0-9]+)*)?$`)
	checkSpacedID  = regexp.MustCompile(`^[A-Z][A-Z0-9]* [0-9]+$`)
	checkSupplier  = regexp.MustCompile(`^[A-Z][A-Za-z.'&-]*(?: (?:&|[A-Z][A-Za-z.'&-]*))+$`)
	checkDigits    = regexp.MustCompile(`^[0-9]+$`)
)

// CheckInvoice independently extracts the four values from a conservative
// subset of plain-text English invoices. Supported means the document follows
// the recognized layout and supplies one unambiguous value for every field;
// accepted additionally requires an exact, strictly graded JSON reply.
// The checker has no access to fixture identities or expected answers.
// It does not interpret prose, tables, images, multilingual labels, or
// multiple invoices. Unrecognized layouts must escalate.
func CheckInvoice(document, reply string) (supported, accepted bool) {
	expected, ok := readInvoice(document)
	if !ok {
		return false, false
	}
	return true, utf8.ValidString(reply) && grade(expected)(reply) == nil
}

func readInvoice(document string) (invoice, bool) {
	var result invoice
	if !utf8.ValidString(document) || len(document) > 16*1024 {
		return result, false
	}
	document = strings.ReplaceAll(document, "\r\n", "\n")
	if strings.ContainsFunc(document, func(r rune) bool {
		return r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
	}) {
		return result, false
	}
	lines := []string{}
	for _, line := range strings.Split(document, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) < 3 || len(lines) > 32 {
		return result, false
	}
	// A single optional supplier heading may precede the invoice number.
	label, value := checkLabel(lines[0], "credit invoice", "tax invoice", "invoice number", "invoice no.", "invoice no", "invoice")
	if label == "" {
		_, supplier := checkLabel(lines[0], "supplier")
		if supplier == "" {
			supplier = lines[0]
		}
		if !checkSupplier.MatchString(supplier) {
			return result, false
		}
		// Bare supplier headings must not contain billing/status labels.
		for _, word := range strings.Fields(strings.ToLower(supplier)) {
			switch strings.Trim(word, ".'") {
			case "invoice", "bill", "credit", "date", "due", "total", "receipt", "cancelled", "draft", "pro", "forma", "estimate", "quote", "paid", "void", "overdue", "statement", "subtotal", "amount", "tax", "purchase", "order", "reference", "balance", "terms", "payment", "not", "pending":
				return result, false
			}
		}
		lines = lines[1:]
		if len(lines) < 3 {
			return result, false
		}
		label, value = checkLabel(lines[0], "credit invoice", "tax invoice", "invoice number", "invoice no.", "invoice no", "invoice")
	}
	credit := label == "credit invoice"
	value = strings.TrimPrefix(value, "#")
	if label == "" || !invoiceReference(value) {
		return result, false
	}
	result.InvoiceNumber = value
	_, value = checkLabel(lines[1], "invoice date", "issue date", "date issued", "issued", "dated", "date")
	result.InvoiceDate = checkDate(value)
	if result.InvoiceDate == "" {
		return result, false
	}

	// Auxiliary billing lines have a fixed meaning and validated values.
	// A second date, number, final total, unknown label, or conflicting
	// currency is unsupported, even if the reply happens to match one.
	seen := map[string]bool{}
	components := map[string]int64{}
	componentCurrency := ""
	originalCurrency := ""
	paid := false
	for _, line := range lines[2:] {
		if strings.EqualFold(line, "paid in full") {
			if paid {
				return result, false
			}
			paid = true
			continue
		}
		if strings.EqualFold(line, "tax already included") || strings.EqualFold(line, "tax included") {
			if seen["tax included"] {
				return result, false
			}
			seen["tax included"] = true
			continue
		}
		if credit && strings.EqualFold(line, "return confirmed.") {
			if seen["return confirmed"] {
				return result, false
			}
			seen["return confirmed"] = true
			continue
		}
		label, value := checkLabel(line,
			"final amount due", "amount payable", "balance to pay", "amount due", "balance due", "total due", "due now", "total",
			"due date", "payment due", "due", "terms",
			"purchase order", "customer id", "bank reference", "delivery note", "reference", "receipt", "order", "po",
			"original paid invoice", "original invoice",
			"service charge", "subtotal", "discount", "net", "tax", "hst", "vat")
		if label == "" {
			for _, suffix := range []string{" payable", " due"} {
				if strings.HasSuffix(strings.ToLower(line), suffix) {
					label, value = "amount due", line[:len(line)-len(suffix)]
					break
				}
			}
		}
		if label == "" || seen[label] {
			return result, false
		}
		seen[label] = true
		switch label {
		case "final amount due", "amount payable", "balance to pay", "amount due", "balance due", "total due", "due now", "total":
			if result.Currency != "" {
				return result, false
			}
			hasCreditNote := strings.HasSuffix(strings.ToLower(value), " (credit)")
			if hasCreditNote {
				value = value[:len(value)-len(" (credit)")]
			}
			currency, amount, ok := checkAmount(value)
			if !ok || (hasCreditNote && !credit) || (credit && amount >= 0) || (!credit && amount < 0) {
				return result, false
			}
			result.Currency, result.TotalMinor = currency, amount
		case "due date", "payment due", "due", "terms":
			if seen["payment date"] {
				return result, false
			}
			seen["payment date"] = true
			if label == "terms" {
				if !strings.HasPrefix(strings.ToLower(value), "until ") {
					return result, false
				}
				value = value[len("until "):]
			}
			due := checkDate(value)
			if due == "" || due < result.InvoiceDate {
				return result, false
			}
		case "purchase order", "customer id", "bank reference", "delivery note", "reference", "receipt", "order", "po":
			if !invoiceReference(value) {
				return result, false
			}
			if label == "po" || label == "purchase order" {
				if seen["purchase order reference"] {
					return result, false
				}
				seen["purchase order reference"] = true
			}
		case "original paid invoice", "original invoice":
			if !credit || seen["original document"] {
				return result, false
			}
			seen["original document"] = true
			ref := value
			if label == "original paid invoice" {
				var amount string
				var ok bool
				ref, amount, ok = strings.Cut(value, ":")
				currency, previousAmount, valid := checkAmount(strings.TrimSpace(amount))
				if !ok || !valid || previousAmount < 0 {
					return result, false
				}
				originalCurrency = currency
				ref = strings.TrimSpace(ref)
			}
			if !invoiceReference(ref) || ref == result.InvoiceNumber {
				return result, false
			}
		default:
			currency, amount, ok := checkAmount(value)
			if !ok || amount < 0 || (componentCurrency != "" && currency != componentCurrency) {
				return result, false
			}
			componentCurrency = currency
			components[label] = amount
		}
	}
	if result.Currency == "" || (paid && result.TotalMinor != 0) ||
		(componentCurrency != "" && componentCurrency != result.Currency) ||
		(originalCurrency != "" && originalCurrency != result.Currency) {
		return result, false
	}
	// If components are shown, require a single base amount and a consistent
	// sum for the simple net/subtotal-plus-tax-and-charges layout.
	if len(components) != 0 {
		net, hasNet := components["net"]
		subtotal, hasSubtotal := components["subtotal"]
		if hasNet == hasSubtotal || credit || (seen["tax included"] && (seen["tax"] || seen["hst"] || seen["vat"])) {
			return result, false
		}
		total := net + subtotal
		for _, charge := range []string{"tax", "hst", "vat", "service charge"} {
			if components[charge] > math.MaxInt64-total {
				return result, false
			}
			total += components[charge]
		}
		if total-components["discount"] != result.TotalMinor {
			return result, false
		}
	}
	return result, true
}

// Labels must consume a complete line prefix and be separated from the value
// by a colon or a space. Callers prefer the most specific labels first.
func checkLabel(line string, labels ...string) (string, string) {
	lower := strings.ToLower(line)
	for _, label := range labels {
		if strings.HasPrefix(lower, label+":") || strings.HasPrefix(lower, label+" ") {
			value := strings.TrimSpace(line[len(label):])
			return label, strings.TrimSpace(strings.TrimPrefix(value, ":"))
		}
	}
	return "", ""
}

func invoiceReference(value string) bool {
	if !checkReference.MatchString(value) || !strings.ContainsAny(value, "0123456789") || checkDate(value) != "" {
		return false
	}
	if strings.Contains(value, " ") {
		if !checkSpacedID.MatchString(value) {
			return false
		}
		prefix, _, _ := strings.Cut(value, " ")
		switch prefix {
		case "DATE", "DUE", "AMOUNT", "TOTAL", "TAX", "ORDER", "PO", "REFERENCE", "INVOICE", "PAYABLE", "BALANCE", "ISSUED", "BILL":
			return false
		}
	}
	return true
}

func checkDate(value string) string {
	for _, layout := range []string{"2006-01-02", "2 Jan 2006", "2 January 2006", "January 2, 2006"} {
		date, err := time.Parse(layout, value)
		if err == nil && date.Year() > 0 {
			return date.Format("2006-01-02")
		}
	}
	return ""
}

// Only currencies with the explicitly supported minor-unit conventions below
// are recognized. This avoids silently assuming two decimals for all codes.
func checkAmount(value string) (string, int64, bool) {
	parts := strings.Split(value, " ")
	if len(parts) < 2 {
		return "", 0, false
	}
	currency := parts[0]
	number := strings.Join(parts[1:], " ")
	if !validCurrency(currency) {
		currency = parts[len(parts)-1]
		number = strings.Join(parts[:len(parts)-1], " ")
	}
	precision := 2
	switch currency {
	case "AUD", "CAD", "CHF", "CNY", "DKK", "EUR", "GBP", "HKD", "INR", "NOK", "NZD", "SEK", "SGD", "USD", "ZAR":
	case "JPY", "KRW", "VND":
		precision = 0
	default:
		return "", 0, false
	}
	negative := strings.HasPrefix(number, "-")
	number = strings.TrimPrefix(number, "-")
	whole, fractional := number, ""
	// Two fractional digits distinguish a decimal marker from the three
	// digits used in grouping. Require explicit cents if a two-digit
	// currency has grouping to avoid ambiguous separators.
	if precision == 2 {
		i := strings.LastIndexAny(number, ".,")
		if i >= 0 {
			if len(number[i+1:]) != 2 || !checkDigits.MatchString(number[i+1:]) ||
				strings.ContainsRune(number[:i], rune(number[i])) {
				return "", 0, false
			}
			whole, fractional = number[:i], number[i+1:]
		} else {
			if !checkDigits.MatchString(number) {
				return "", 0, false
			}
			fractional = "00"
		}
	}
	if !checkDigits.MatchString(whole) {
		separators := ",. '"
		if precision == 0 {
			// Accept only conventional comma grouping for these integers.
			separators = ","
		}
		separator := strings.IndexAny(whole, separators)
		if separator < 1 || separator > 3 {
			return "", 0, false
		}
		groups := strings.Split(whole, string(whole[separator]))
		for i, group := range groups {
			if !checkDigits.MatchString(group) || (i > 0 && len(group) != 3) {
				return "", 0, false
			}
		}
		whole = strings.Join(groups, "")
	}
	digits := whole + fractional
	if negative {
		digits = "-" + digits
	}
	amount, err := strconv.ParseInt(digits, 10, 64)
	return currency, amount, err == nil
}
