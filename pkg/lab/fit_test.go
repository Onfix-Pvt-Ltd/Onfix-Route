package lab

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
)

func fitExample(group int, family string, feature float64, success bool) Sample {
	return Sample{
		Group: fmt.Sprintf("task-%04d", group), Family: family,
		X: [6]float64{feature, 0.5, 0.5, 0.5, 0.5, 0.5}, Success: success,
	}
}

func mustFitProbability(t *testing.T, predictor *Predictor, family string, x [6]float64) float64 {
	t.Helper()
	p, ok := predictor.Predict(family, x)
	if !ok || !(p > 0 && p < 1) {
		t.Fatalf("Predict(%q, %v) = (%v, %v), want finite probability in (0, 1)", family, x, p, ok)
	}
	return p
}

func TestFitLearnsFeatureAndFamily(t *testing.T) {
	var train []Sample
	for i := range 200 {
		feature := .1
		if i%2 == 0 {
			feature = .9
		}
		train = append(train, fitExample(i, "features", feature, i%2 == 0))
		train = append(train, fitExample(i+200, "easy", feature, true))
		train = append(train, fitExample(i+400, "hard", feature, false))
	}
	p := Fit(train)
	low := mustFitProbability(t, p, "features", fitExample(0, "", .1, false).X)
	high := mustFitProbability(t, p, "features", fitExample(0, "", .9, false).X)
	easy := mustFitProbability(t, p, "easy", fitExample(0, "", .5, false).X)
	hard := mustFitProbability(t, p, "hard", fitExample(0, "", .5, false).X)
	if low > .10 || high < .90 || easy < .95 || hard > .05 {
		t.Fatalf("unexpected learned probabilities: low=%v high=%v easy=%v hard=%v", low, high, easy, hard)
	}
}

func TestFitCalibratesKnownFrequencies(t *testing.T) {
	var train []Sample
	for i := range 1000 {
		feature, success := .1, i%10 < 2
		if i >= 500 {
			feature, success = .9, i%10 < 8
		}
		train = append(train, fitExample(i, "invoice", feature, success))
	}
	p := Fit(train)
	prob := mustFitProbability(t, p, "invoice", train[0].X)
	if math.Abs(prob-.2) > .04 {
		t.Errorf("predicted %v for observed frequency .2", prob)
	}
	prob = mustFitProbability(t, p, "invoice", train[500].X)
	if math.Abs(prob-.8) > .04 {
		t.Errorf("predicted %v for observed frequency .8", prob)
	}
}

func TestFitRareFailuresAndSingleClass(t *testing.T) {
	for _, successes := range []int{0, 396, 400} {
		t.Run(fmt.Sprint(successes), func(t *testing.T) {
			var train []Sample
			for i := range 400 {
				train = append(train, fitExample(i, "invoice", .5, i < successes))
			}
			p := mustFitProbability(t, Fit(train), "invoice", train[0].X)
			expected := float64(successes) / 400
			if math.Abs(p-expected) > .025 {
				t.Fatalf("predicted %v for observed fraction %v", p, expected)
			}
		})
	}
}

func TestFitAbstainsForInsufficientIndependentGroups(t *testing.T) {
	var train []Sample
	for i := range 100 {
		train = append(train, fitExample(i%2, "tiny", .9, true))
	}
	for i := range 4 {
		train = append(train, fitExample(i+100, "small", .9, true))
	}
	p := Fit(train)
	for _, family := range []string{"tiny", "unseen"} {
		if _, ok := p.Predict(family, train[0].X); ok {
			t.Errorf("expected abstention for %q", family)
		}
	}
	prob := mustFitProbability(t, p, "small", train[0].X)
	if prob >= .9 {
		t.Fatalf("only four independent groups should not imply a near-certain probability: %v", prob)
	}
	if _, ok := Fit(nil).Predict("small", train[0].X); ok {
		t.Error("expected abstention with empty data")
	}
}

func TestFitInputOrderStability(t *testing.T) {
	var train []Sample
	for i := range 80 {
		family := "invoice"
		if i%3 == 0 {
			family = "code"
		}
		train = append(train, fitExample(i/2, family, float64(i%7)/6, i%5 != 0))
	}
	first := Fit(train)
	shuffled := append([]Sample(nil), train...)
	rand.New(rand.NewSource(1)).Shuffle(len(shuffled), func(i, j int) {
		shuffled[i], shuffled[j] = shuffled[j], shuffled[i]
	})
	second := Fit(shuffled)
	for _, row := range train {
		a := mustFitProbability(t, first, row.Family, row.X)
		b := mustFitProbability(t, second, row.Family, row.X)
		if a != b {
			t.Fatalf("permutation changed %s %v from %v to %v", row.Family, row.X, a, b)
		}
	}
}

func TestFitInnerScoresExcludeEntireGroup(t *testing.T) {
	var train []Sample
	for i := range 20 {
		train = append(train, fitExample(i, "invoice", .5, i%3 == 0))
		train = append(train, fitExample(i, "code", .7, i%4 == 0))
	}
	changed := append([]Sample(nil), train...)
	held := changed[0].Group
	for i := range changed {
		if changed[i].Group == held {
			changed[i].Success = !changed[i].Success
		}
	}
	originalRows, _ := prepareFitRows(train)
	changedRows, _ := prepareFitRows(changed)
	originalFolds, changedFolds := innerFitFolds(originalRows), innerFitFolds(changedRows)
	for group, fold := range originalFolds {
		if changedFolds[group] != fold {
			t.Fatalf("inner fold for group %s changed with outcomes", group)
		}
	}
	originalScores := groupedFitScores(originalRows)
	changedScores := groupedFitScores(changedRows)
	checked := 0
	for i, original := range originalScores {
		if originalRows[original.index].Group == held {
			checked++
			if changedScores[i].index != original.index || changedScores[i].score != original.score {
				t.Fatalf("scores for held group %s changed with its outcomes", held)
			}
		}
	}
	if checked != 2 {
		t.Fatalf("checked %d held group scores, want both family rows", checked)
	}
}

func TestFitRepeatedGroupsRetainEqualWeight(t *testing.T) {
	var train []Sample
	for i := range 8 {
		train = append(train, fitExample(i, "invoice", .5, i%2 == 0))
	}
	manyCopies := append([]Sample(nil), train...)
	for range 200 {
		manyCopies = append(manyCopies, train[0])
	}
	original := mustFitProbability(t, Fit(train), "invoice", train[0].X)
	copied := mustFitProbability(t, Fit(manyCopies), "invoice", train[0].X)
	if math.Abs(original-copied) > 1e-7 {
		t.Fatalf("repeating a group changed prediction from %v to %v", original, copied)
	}
}

func TestFitInvalidFeatures(t *testing.T) {
	var train []Sample
	for i := range 20 {
		train = append(train, fitExample(i, "invoice", .5, true))
	}
	valid := Fit(train)
	for _, invalid := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -.001, 1.001} {
		row := fitExample(21, "invoice", invalid, false)
		if _, ok := valid.Predict("invoice", row.X); ok {
			t.Errorf("accepted invalid prediction feature %v", invalid)
		}
		withInvalid := Fit(append(append([]Sample(nil), train...), row))
		if mustFitProbability(t, valid, "invoice", train[0].X) != mustFitProbability(t, withInvalid, "invoice", train[0].X) {
			t.Errorf("invalid training feature %v influenced prediction", invalid)
		}
	}
}
