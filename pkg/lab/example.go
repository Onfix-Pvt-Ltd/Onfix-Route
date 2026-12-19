package lab

import "fmt"

// Example is a completely scripted teaching example. There are no prompts,
// providers, or real grades involved. It must never enter a comparison journal.
func ExampleSource() Source {
	return Source{ID: "sample", Suite: "sample", Illustrative: true, Tasks: 300, FirstMS: 2000, TotalMS: 15000,
		Models:   []Model{{"sample_ref", "Reference"}, {"sample_small", "Compact"}, {"sample_mid", "Specialist"}},
		Families: []string{"invoice", "code", "question"}}
}

func Example() []Case {
	data := make([]Case, 300)
	for i := range data {
		family := "invoice"
		if i >= 180 {
			family = "code"
		}
		if i >= 240 {
			family = "question"
		}
		id := fmt.Sprintf("sample-%04d", i+1)
		size := float64((i*37)%101) / 100
		complex := size > .72
		supported := family == "invoice" && i%6 != 1
		// Model and checker outcomes are scripted separately to illustrate both a
		// missed error and the cost of unnecessary retries.
		ok := !complex && family != "code" || family == "question" || i%3 == 2
		refOK := i%71 != 9
		midOK := family != "code" || i%5 != 0
		c := Case{Task: id, Group: fmt.Sprintf("example-%03d", i/2), Family: family, Checks: supported,
			X: [6]float64{size, size, .5, 0, size, .25}, Results: map[string]Outcome{}}
		c.Results["sample_ref"] = Outcome{refOK, true, supported && refOK, 420 + size*720, 1740 + size*910, num(.009 + .003*size)}
		c.Results["sample_small"] = Outcome{ok, true, supported && (ok && i%53 != 5 || i == 27), 150 + size*290, 450 + size*850, num(.0012 + .0008*size)}
		c.Results["sample_mid"] = Outcome{midOK, true, supported && midOK, 260 + size*490, 1160 + size*830, num(.004 + .001*size)}
		data[i] = c
	}
	return data
}
