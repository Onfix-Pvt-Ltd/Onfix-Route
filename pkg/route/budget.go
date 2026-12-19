package route

import "math"

// ChargeBound is pure. Rates are USD per million tokens. InputUnits must
// include the caller's framing allowance. Monetary values use nano-USD so
// that many small holds can be added without rounding a balance upwards.
func ChargeBound(m Model, inputUnits, outputTokens, choices int) (int64, bool) {
	if m.BudgetUSD == 0 {
		return 0, true
	}
	if m.InputRate == nil || m.OutputRate == nil || inputUnits < 1 || inputUnits > 64<<20 || outputTokens < 1 || outputTokens > m.OutputLimit || outputTokens > 1_000_000 || choices < 1 || choices > 128 {
		return 0, false
	}
	in, out := *m.InputRate, *m.OutputRate
	if in < 0 || out < 0 || in > 1_000_000 || out > 1_000_000 || math.IsNaN(in) || math.IsNaN(out) {
		return 0, false
	}
	return int64(math.Ceil((float64(inputUnits)*in + float64(outputTokens*choices)*out) * 1000)), true
}
