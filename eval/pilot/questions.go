package pilot

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"llmr.local/eval/fixture"
)

func question(text string, answer, wrong any) fixture.Task {
	want := fmt.Sprint(answer)
	return fixture.Task{
		Family:   "question",
		Messages: []fixture.Message{{Role: "user", Content: text + "\nReturn only the exact answer, with no explanation or formatting."}},
		Example:  want,
		Wrong:    fmt.Sprint(wrong),
		Grade: func(raw string) error {
			if strings.TrimSpace(raw) != want {
				return errors.New("incorrect exact answer")
			}
			return nil
		},
	}
}

// Eight variants each of thirteen deterministic reasoning and retrieval
// exercises. Integer arithmetic and calendar calculations produce the keys.
func questions() []fixture.Task {
	tasks := make([]fixture.Task, 0, 104)
	for i := 0; i < 8; i++ {
		a, b, c := 13+3*i, 8+2*i, 4+i%3
		value := a*b - c*(b-1)
		tasks = append(tasks, question(fmt.Sprintf("Compute (%d × %d) − (%d × (%d − 1)). Give the integer.", a, b, c, b), value, value+1))

		open, first, second, damaged := 120+i*7, 43+i, 24+i*2, 3+i%4
		tasks = append(tasks, question(fmt.Sprintf("A storeroom starts with %d lamps, receives a box of %d, and ships %d. Of those shipped lamps, %d damaged lamps are sent back to the storeroom. How many lamps are now physically in the storeroom?", open, first, second, damaged),
			open+first-second+damaged, open+first-second))

		minutes, seconds := 14+i*9, 10+i*5
		tasks = append(tasks, question(fmt.Sprintf("A recording lasts %d minutes and %d seconds. Two copies play in succession at normal speed, with a pause of 15 seconds between them. Give the total elapsed seconds.", minutes, seconds),
			2*(minutes*60+seconds)+15, 2*(minutes*60+seconds)))

		cycle, size := 19+i*11, 5+i
		tasks = append(tasks, question(fmt.Sprintf("A circular locker index starts at 0, increments once per operation, and wraps from %d to 0. After %d operations, what integer index is shown?", size-1, cycle),
			cycle%size, (cycle+1)%size))

		price, discount := 1275+i*41, 13+i*2
		tasks = append(tasks, question(fmt.Sprintf("An item costs %d cents. The store discounts the full price by %d%% and rounds the resulting payable price down to the nearest whole cent. What is the integer price in cents?", price, discount),
			price*(100-discount)/100, price*(100-discount)/100+1))

		start, offset := time.Date(2024+i%2, time.February, 23+i%4, 0, 0, 0, 0, time.UTC), 5+i*3
		tasks = append(tasks, question(fmt.Sprintf("A deadline is exactly %d calendar days after %s. Give the deadline in YYYY-MM-DD format, with the starting date counted as day zero.", offset, start.Format("2006-01-02")),
			start.AddDate(0, 0, offset).Format("2006-01-02"), start.AddDate(0, 0, offset-1).Format("2006-01-02")))

		leftStart, leftEnd, rightStart, rightEnd := 3+i, 16+i, 8+2*i, 21+2*i
		overlap := min(leftEnd, rightEnd) - max(leftStart, rightStart)
		tasks = append(tasks, question(fmt.Sprintf("One booking occupies integer minute intervals [%d, %d), another [%d, %d). How many minutes do they overlap? Endpoints on the right are excluded.", leftStart, leftEnd, rightStart, rightEnd), overlap, overlap+1))

		scores := []struct {
			name  string
			score int
		}{{"A", 19 + i*9}, {"B", 73 - i*7}, {"C", 52 + i*3}, {"D", 35 - i*2}}
		rankingText := fmt.Sprintf("Four entrants have scores A=%d, B=%d, C=%d, D=%d. Rank the scores in descending order, breaking ties by alphabetical entrant name. Which entrant ranks second? Return its letter.",
			scores[0].score, scores[1].score, scores[2].score, scores[3].score)
		sort.SliceStable(scores, func(a, b int) bool { return scores[a].score > scores[b].score })
		tasks = append(tasks, question(rankingText, scores[1].name, scores[0].name))

		viaB, bToD, viaC, cToD, direct := 2+i, 10-i, 4+i*2, 3+i%3, 13+i
		tasks = append(tasks, question(fmt.Sprintf("A directed graph has edges A→B (cost %d), B→D (%d), A→C (%d), C→D (%d), and A→D (%d). There are no other edges. What is the lowest total cost from A to D?", viaB, bToD, viaC, cToD, direct),
			min(viaB+bToD, viaC+cToD, direct), min(viaB+bToD, viaC+cToD, direct)+1))

		threshold := 7 + i
		numbers := []int{2 + i, 9 + i, 7 + i, 11 - i, 20, 5 + i*2, 14}
		count := 0
		for _, n := range numbers {
			if n > threshold && n%2 == 0 {
				count++
			}
		}
		tasks = append(tasks, question(fmt.Sprintf("Measurements: %v. How many measurements are both strictly greater than %d and even? Count each occurrence.", numbers, threshold), count, count+1))

		step, initial, term := 4+i, 3*i-7, 6+i
		tasks = append(tasks, question(fmt.Sprintf("An arithmetic sequence begins with %d (term 1). Each next term adds %d. Give term %d.", initial, step, term),
			initial+(term-1)*step, initial+term*step))

		key := 204 + i*11
		tasks = append(tasks, question(fmt.Sprintf("The shipping ledger lists crate %d as inspected at Lime depot, crate %d at Flint depot, and crate %d at Birch depot. An update transfers crate %d from Flint to Cedar. At which depot is crate %d currently recorded? Give the depot name.",
			key, key+1, key+2, key+1, key+1), "Cedar", "Flint"))

		boxes, units := 6+i, 8+i*2
		tasks = append(tasks, question(fmt.Sprintf("Un taller compra %d cajas con %d tornillos en cada caja. Utiliza 11 tornillos. ¿Cuántos quedan? Responde con un número entero.", boxes, units),
			boxes*units-11, boxes*units))
	}
	return tasks
}
