package lab

import (
	"hash/fnv"
	"math"
	"sort"
	"strings"
)

// Sample is one independently graded outcome for a single deployment.
// Group identifies related tasks for weighting and calibration splits.
type Sample struct {
	Group   string
	Family  string
	X       [6]float64
	Success bool
}

// Predictor estimates the probability of success for an offline experiment.
// Its fields contain only parameters fitted on the supplied training rows.
type Predictor struct {
	model       familyLogistic
	calibration []float64
	support     map[string]int
}

// Fit trains a regularized logistic model and calibrates it on grouped,
// out-of-fold training predictions. Each group contributes total weight one,
// regardless of how many related tasks it contains.
func Fit(train []Sample) *Predictor {
	rows, support := prepareFitRows(train)
	p := &Predictor{support: make(map[string]int)}
	p.model = fitFamilyLogistic(rows)

	var calibrationRows []logisticRow
	for _, pred := range groupedFitScores(rows) {
		row := rows[pred.index]
		if support[row.Family] < 4 {
			continue
		}
		p.support[row.Family] = support[row.Family]
		calibrationRows = append(calibrationRows, logisticRow{
			x:       []float64{1, pred.score},
			success: row.Success,
			weight:  row.weight,
		})
	}
	if len(calibrationRows) > 0 {
		p.calibration = fitLogistic(calibrationRows, []float64{0, 1}, []float64{1, 4})
		if p.calibration[1] < 0 {
			// An unreliable ranking can support a constant calibration, but
			// an apparent reversal in the inner sample should not be amplified.
			for i := range calibrationRows {
				calibrationRows[i].x = calibrationRows[i].x[:1]
			}
			intercept := fitLogistic(calibrationRows, []float64{0}, []float64{1})
			p.calibration = []float64{intercept[0], 0}
		}
	}
	return p
}

// Predict returns a calibrated probability for a supported family and a valid
// normalized feature vector. Unsupported families produce ok=false.
func (p *Predictor) Predict(family string, x [6]float64) (probability float64, ok bool) {
	if p == nil || len(p.calibration) != 2 || p.support[family] < 4 || !validFitFeatures(x) {
		return 0, false
	}
	score, known := p.model.score(family, x)
	if !known {
		return 0, false
	}
	probability = logisticProbability(p.calibration[0] + p.calibration[1]*score)
	// Shrink extreme estimates based on distinct family groups. A handful of
	// related observations cannot justify near-certain probabilities.
	groups := float64(p.support[family])
	return (groups*probability + 1) / (groups + 2), true
}

type weightedFitRow struct {
	Sample
	weight float64
}

func validFitFeatures(x [6]float64) bool {
	for _, feature := range x {
		if !(feature >= 0 && feature <= 1) {
			return false
		}
	}
	return true
}

func prepareFitRows(samples []Sample) ([]weightedFitRow, map[string]int) {
	rows := make([]weightedFitRow, 0, len(samples))
	counts := make(map[string]int)
	familyGroups := make(map[string]map[string]bool)
	for _, sample := range samples {
		if strings.TrimSpace(sample.Group) == "" || strings.TrimSpace(sample.Family) == "" || !validFitFeatures(sample.X) {
			continue
		}
		rows = append(rows, weightedFitRow{Sample: sample})
		counts[sample.Group]++
		if familyGroups[sample.Family] == nil {
			familyGroups[sample.Family] = make(map[string]bool)
		}
		familyGroups[sample.Family][sample.Group] = true
	}
	// All fitting sums and folds use a canonical order independent of the
	// original input permutation.
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.Group != b.Group {
			return a.Group < b.Group
		}
		if a.Family != b.Family {
			return a.Family < b.Family
		}
		for k := range a.X {
			if a.X[k] != b.X[k] {
				return a.X[k] < b.X[k]
			}
		}
		return !a.Success && b.Success
	})
	for i := range rows {
		rows[i].weight = 1 / float64(counts[rows[i].Group])
	}
	support := make(map[string]int, len(familyGroups))
	for family, groups := range familyGroups {
		support[family] = len(groups)
	}
	return rows, support
}

type familyLogistic struct {
	coefficients []float64
	familyIndex  map[string]int
}

// The first six coefficients are shared feature effects; each family has its
// own regularized intercept. Group identifiers are never model inputs.
func fitFamilyLogistic(rows []weightedFitRow) familyLogistic {
	families := make(map[string]int)
	for _, row := range rows {
		families[row.Family] = 0
	}
	names := make([]string, 0, len(families))
	for family := range families {
		names = append(names, family)
	}
	sort.Strings(names)
	for i, family := range names {
		families[family] = i + 6
	}
	size := 6 + len(names)
	prior := make([]float64, size)
	penalties := make([]float64, size)
	for i := range penalties {
		penalties[i] = 1
		if i >= 6 {
			penalties[i] = 0.5
		}
	}
	data := make([]logisticRow, 0, len(rows))
	for _, row := range rows {
		features := make([]float64, size)
		for i, value := range row.X {
			features[i] = 2*value - 1
		}
		features[families[row.Family]] = 1
		data = append(data, logisticRow{features, row.Success, row.weight})
	}
	return familyLogistic{fitLogistic(data, prior, penalties), families}
}

func (m familyLogistic) score(family string, x [6]float64) (float64, bool) {
	index, known := m.familyIndex[family]
	if !known {
		return 0, false
	}
	score := m.coefficients[index]
	for i, value := range x {
		score += m.coefficients[i] * (2*value - 1)
	}
	return score, true
}

type fitGroup struct {
	name     string
	hash     uint64
	families []string
}

// Group folds are balanced across workload families and assigned without
// consulting any outcomes. A group spanning families is kept intact.
func innerFitFolds(rows []weightedFitRow) map[string]int {
	var groups []fitGroup
	for _, row := range rows {
		if len(groups) == 0 || groups[len(groups)-1].name != row.Group {
			h := fnv.New64a()
			_, _ = h.Write([]byte(row.Group))
			groups = append(groups, fitGroup{name: row.Group, hash: h.Sum64()})
		}
		group := &groups[len(groups)-1]
		if len(group.families) == 0 || group.families[len(group.families)-1] != row.Family {
			group.families = append(group.families, row.Family)
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].hash == groups[j].hash {
			return groups[i].name < groups[j].name
		}
		return groups[i].hash < groups[j].hash
	})
	const folds = 4
	counts := [folds]int{}
	familyCounts := [folds]map[string]int{}
	for i := range familyCounts {
		familyCounts[i] = make(map[string]int)
	}
	assignments := make(map[string]int, len(groups))
	for _, group := range groups {
		best, bestScore := 0, math.MaxInt
		for fold := range counts {
			score := 0
			for _, family := range group.families {
				score += familyCounts[fold][family]
			}
			if score < bestScore || (score == bestScore && counts[fold] < counts[best]) {
				best, bestScore = fold, score
			}
		}
		assignments[group.name] = best
		counts[best]++
		for _, family := range group.families {
			familyCounts[best][family]++
		}
	}
	return assignments
}

type fitScore struct {
	index int
	score float64
}

func groupedFitScores(rows []weightedFitRow) []fitScore {
	folds := innerFitFolds(rows)
	scores := make([]fitScore, 0, len(rows))
	for fold := range 4 {
		var train []weightedFitRow
		for _, row := range rows {
			if folds[row.Group] != fold {
				train = append(train, row)
			}
		}
		model := fitFamilyLogistic(train)
		for i, row := range rows {
			if folds[row.Group] != fold {
				continue
			}
			if score, known := model.score(row.Family, row.X); known {
				scores = append(scores, fitScore{i, score})
			}
		}
	}
	return scores
}

type logisticRow struct {
	x       []float64
	success bool
	weight  float64
}

func logisticProbability(score float64) float64 {
	if score < 0 {
		exp := math.Exp(score)
		return exp / (1 + exp)
	}
	return 1 / (1 + math.Exp(-score))
}

func logisticDot(a, b []float64) float64 {
	var sum float64
	for i := range a {
		sum += a[i] * b[i]
	}
	return sum
}

func logisticLoss(rows []logisticRow, coefficients, prior, penalties []float64) float64 {
	var loss float64
	for _, row := range rows {
		score := logisticDot(coefficients, row.x)
		if row.success {
			score = -score
		}
		// Stable softplus, including completely separated training data.
		loss += row.weight * (math.Max(0, score) + math.Log1p(math.Exp(-math.Abs(score))))
	}
	for i, coefficient := range coefficients {
		delta := coefficient - prior[i]
		loss += 0.5 * penalties[i] * delta * delta
	}
	return loss
}

// Damped Newton optimization of the weighted, strictly convex penalized
// Bernoulli loss. Positive penalties guarantee a unique finite solution even
// when every training outcome is the same.
func fitLogistic(rows []logisticRow, prior, penalties []float64) []float64 {
	coefficients := append([]float64(nil), prior...)
	size := len(prior)
	loss := logisticLoss(rows, coefficients, prior, penalties)
	for range 50 {
		gradient := make([]float64, size)
		hessian := make([][]float64, size)
		for i := range hessian {
			hessian[i] = make([]float64, size)
			hessian[i][i] = penalties[i]
			gradient[i] = penalties[i] * (coefficients[i] - prior[i])
		}
		for _, row := range rows {
			probability := logisticProbability(logisticDot(coefficients, row.x))
			residual := probability
			if row.success {
				residual--
			}
			curvature := row.weight * probability * (1 - probability)
			for i, value := range row.x {
				gradient[i] += row.weight * residual * value
				for j := 0; j <= i; j++ {
					hessian[i][j] += curvature * value * row.x[j]
				}
			}
		}
		delta := solveLogisticNewton(hessian, gradient)
		var largest float64
		for _, step := range delta {
			largest = math.Max(largest, math.Abs(step))
		}
		if largest < 1e-8 {
			break
		}
		accepted := false
		candidate := make([]float64, size)
		for step := 1.0; step >= 1e-8; step /= 2 {
			for i, coefficient := range coefficients {
				candidate[i] = coefficient - step*delta[i]
			}
			candidateLoss := logisticLoss(rows, candidate, prior, penalties)
			if candidateLoss < loss {
				coefficients = candidate
				loss = candidateLoss
				accepted = true
				break
			}
		}
		if !accepted {
			break
		}
	}
	return coefficients
}

// Cholesky factorization and triangular solves for the positive-definite
// Hessian. Only its lower triangle is needed, and it is overwritten here.
func solveLogisticNewton(hessian [][]float64, gradient []float64) []float64 {
	for i := range hessian {
		for j := 0; j <= i; j++ {
			sum := hessian[i][j]
			for k := 0; k < j; k++ {
				sum -= hessian[i][k] * hessian[j][k]
			}
			if i == j {
				hessian[i][j] = math.Sqrt(sum)
			} else {
				hessian[i][j] = sum / hessian[j][j]
			}
		}
	}
	delta := append([]float64(nil), gradient...)
	for i := range delta {
		for j := 0; j < i; j++ {
			delta[i] -= hessian[i][j] * delta[j]
		}
		delta[i] /= hessian[i][i]
	}
	for i := len(delta) - 1; i >= 0; i-- {
		for j := i + 1; j < len(delta); j++ {
			delta[i] -= hessian[j][i] * delta[j]
		}
		delta[i] /= hessian[i][i]
	}
	return delta
}
