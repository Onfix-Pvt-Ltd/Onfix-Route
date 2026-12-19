// Package code contains bounded repository-edit tasks and their hidden graders.
package code

import (
	"encoding/json"
	"fmt"
	"strings"

	"llmr.local/eval/fixture"
)

type definition struct {
	path        string
	packageName string
	function    string
	parameters  []string
	returnType  string
	issue       string
	bug         string
	fix         string
	tests       []hiddenTest
}

type hiddenTest struct {
	input []int64
	want  value
}

func intTest(want int64, input ...int64) hiddenTest {
	return hiddenTest{input: input, want: value{integer: want}}
}

func boolTest(want bool, input ...int64) hiddenTest {
	return hiddenTest{input: input, want: value{boolean: want, isBool: true}}
}

func (d definition) source(expression string) string {
	return fmt.Sprintf("package %s\n\nfunc %s(%s int64) %s {\n\treturn %s\n}\n",
		d.packageName, d.function, strings.Join(d.parameters, ", "), d.returnType, expression)
}

func response(expression string) string {
	b, _ := json.Marshal(struct {
		Replacement string `json:"replacement"`
	}{Replacement: expression})
	return string(b)
}

// Tasks returns twelve independent edits. Prompts contain only the buggy source
// and issue. Example and Wrong are fixtures for the offline mock and tests.
func Tasks() []fixture.Task {
	tasks := make([]fixture.Task, 0, len(definitions))
	for i, d := range definitions {
		tasks = append(tasks, fixture.Task{
			ID:     fmt.Sprintf("code-%02d", i+1),
			Family: "code",
			Messages: []fixture.Message{
				{Role: "system", Content: "Fix the repository issue by replacing just the return expression. Reply with one JSON object containing only a replacement string, for example {\"replacement\":\"x + 1\"}. Use the existing parameter names, decimal integer or Boolean literals, parentheses, arithmetic (+, -, *, /, %), comparisons, and Boolean operators (&&, ||, !). No calls or additional statements. The grader bounds intermediate integers to the range -1000000000 through 1000000000. Trust only the stated input contract."},
				{Role: "user", Content: fmt.Sprintf("Issue: %s\n\nFile: %s\n```go\n%s```", d.issue, d.path, d.source(d.bug))},
			},
			Example: response(d.fix),
			Wrong:   response(d.bug),
			Grade:   d.grade,
		})
	}
	return tasks
}

// Source returns a public fixture file and issue, without its hidden tests.
func Source(id string) (path, source, issue string) {
	for i, d := range definitions {
		if id == fmt.Sprintf("code-%02d", i+1) {
			return d.path, d.source(d.bug), d.issue
		}
	}
	return "", "", ""
}

var definitions = []definition{
	{
		path: "shipping/free.go", packageName: "shipping", function: "FreeForOrder",
		parameters: []string{"total", "threshold"}, returnType: "bool",
		issue: "Free shipping applies at or above the minimum order total. Both arguments are nonnegative cents.",
		bug:   "total > threshold",
		fix:   "total >= threshold",
		tests: []hiddenTest{
			boolTest(false, 4999, 5000), boolTest(true, 5000, 5000), boolTest(true, 5001, 5000),
			boolTest(true, 0, 0), boolTest(false, 0, 1), boolTest(true, 9000, 100),
		},
	},
	{
		path: "pagination/offset.go", packageName: "pagination", function: "Offset",
		parameters: []string{"page", "size"}, returnType: "int64",
		issue: "The API uses one-based page numbers but the database expects a zero-based row offset. Page and size are positive.",
		bug:   "page * size",
		fix:   "(page - 1) * size",
		tests: []hiddenTest{
			intTest(0, 1, 20), intTest(20, 2, 20), intTest(50, 6, 10),
			intTest(0, 1, 1), intTest(2, 3, 1), intTest(99900, 1000, 100),
		},
	},
	{
		path: "auth/window.go", packageName: "auth", function: "ValidWindow",
		parameters: []string{"now", "start", "end"}, returnType: "bool",
		issue: "A credential is valid in the half-open time window [start, end). The arguments are integer timestamps, and start <= end.",
		bug:   "now >= start && now <= end",
		fix:   "now >= start && now < end",
		tests: []hiddenTest{
			boolTest(false, 9, 10, 20), boolTest(true, 10, 10, 20), boolTest(true, 19, 10, 20),
			boolTest(false, 20, 10, 20), boolTest(false, 21, 10, 20), boolTest(false, 4, 4, 4),
			boolTest(true, -4, -5, -3),
		},
	},
	{
		path: "quota/admission.go", packageName: "quota", function: "Allows",
		parameters: []string{"limit", "used", "amount"}, returnType: "bool",
		issue: "Admit an allocation only when its requested amount is nonnegative and used plus amount is at most limit. Limit and used are nonnegative, but used may already exceed limit. All three values are at most 100000000 in magnitude.",
		bug:   "used < limit && amount <= limit",
		fix:   "amount >= 0 && used <= limit && amount <= limit - used",
		tests: []hiddenTest{
			boolTest(true, 100, 80, 20), boolTest(false, 100, 80, 21),
			boolTest(false, 10, 9, -1), boolTest(true, 10, 10, 0),
			boolTest(false, 10, 11, 0), boolTest(false, 10, 10, 1), boolTest(true, 0, 0, 0),
		},
	},
	{
		path: "queue/batches.go", packageName: "queue", function: "BatchCount",
		parameters: []string{"items", "size"}, returnType: "int64",
		issue: "Return how many batches are needed to hold every queued item. Items are nonnegative, size is positive, and both are at most 1000000.",
		bug:   "items / size",
		fix:   "(items + size - 1) / size",
		tests: []hiddenTest{
			intTest(0, 0, 10), intTest(1, 1, 10), intTest(1, 10, 10), intTest(2, 11, 10),
			intTest(3, 20, 7), intTest(12, 12, 1), intTest(100, 999999, 10000),
		},
	},
	{
		path: "billing/discount.go", packageName: "billing", function: "DiscountedPrice",
		parameters: []string{"price", "discount"}, returnType: "int64",
		issue: "Return the payable price in cents after applying a whole percentage discount, rounded down to the nearest cent. Price is from 0 to 1000000 cents and discount is from 0 to 100.",
		bug:   "price - price * discount / 100",
		fix:   "price * (100 - discount) / 100",
		tests: []hiddenTest{
			intTest(80, 100, 20), intTest(0, 1, 1), intTest(8, 9, 5),
			intTest(99, 99, 0), intTest(0, 1000, 100), intTest(75, 101, 25),
			intTest(0, 0, 90), intTest(809999, 999999, 19),
		},
	},
	{
		path: "calendar/overlap.go", packageName: "calendar", function: "Overlaps",
		parameters: []string{"aStart", "aEnd", "bStart", "bEnd"}, returnType: "bool",
		issue: "Two nonempty half-open booking intervals overlap if they share at least one time instant. Adjacent bookings must be allowed.",
		bug:   "aStart <= bEnd && bStart <= aEnd",
		fix:   "aStart < bEnd && bStart < aEnd",
		tests: []hiddenTest{
			boolTest(false, 1, 3, 3, 6), boolTest(true, 1, 4, 3, 6),
			boolTest(true, 1, 6, 2, 3), boolTest(true, 2, 3, 1, 6),
			boolTest(false, 5, 8, 1, 3), boolTest(true, 10, 20, 10, 20),
			boolTest(false, 3, 6, 1, 3),
		},
	},
	{
		path: "cache/expiry.go", packageName: "cache", function: "Expired",
		parameters: []string{"now", "created", "ttl"}, returnType: "bool",
		issue: "An entry expires once its age reaches its TTL. A clock reading earlier than creation must never expire the entry. Timestamps are between -100000000 and 100000000 and TTL is nonnegative.",
		bug:   "now - created > ttl",
		fix:   "now - created >= ttl",
		tests: []hiddenTest{
			boolTest(false, 99, 100, 0), boolTest(true, 100, 100, 0),
			boolTest(false, 129, 100, 30), boolTest(true, 130, 100, 30),
			boolTest(true, 131, 100, 30), boolTest(true, -50, -60, 10),
			boolTest(false, -60, -50, 0),
		},
	},
	{
		path: "client/retry.go", packageName: "client", function: "Retryable",
		parameters: []string{"status", "attempt", "max"}, returnType: "bool",
		issue: "Retry only HTTP 429 or a status in 500 through 599, and only if fewer than max attempts have already been made. Attempt and max are nonnegative.",
		bug:   "status == 429 || status >= 500 && attempt < max",
		fix:   "(status == 429 || status >= 500 && status <= 599) && attempt < max",
		tests: []hiddenTest{
			boolTest(true, 429, 1, 3), boolTest(false, 429, 3, 3),
			boolTest(true, 500, 0, 1), boolTest(true, 599, 1, 2),
			boolTest(false, 600, 0, 2), boolTest(false, 404, 0, 3),
			boolTest(false, 200, 0, 3), boolTest(false, 503, 4, 3),
			boolTest(false, 500, 0, 0),
		},
	},
	{
		path: "metrics/percent.go", packageName: "metrics", function: "WholePercent",
		parameters: []string{"part", "total"}, returnType: "int64",
		issue: "Return the integer percentage of total represented by part, rounding down. Total is between 1 and 1000000, and 0 <= part <= total.",
		bug:   "part / total * 100",
		fix:   "part * 100 / total",
		tests: []hiddenTest{
			intTest(0, 0, 20), intTest(100, 20, 20), intTest(33, 1, 3),
			intTest(66, 2, 3), intTest(50, 1, 2), intTest(1, 10, 1000),
			intTest(99, 999999, 1000000),
		},
	},
	{
		path: "grid/bounds.go", packageName: "grid", function: "InBounds",
		parameters: []string{"row", "col", "height", "width"}, returnType: "bool",
		issue: "Coordinates are zero based, with rows constrained by grid height and columns by width. Height and width are nonnegative and may differ or be zero.",
		bug:   "row >= 0 && row < width && col >= 0 && col < height",
		fix:   "row >= 0 && row < height && col >= 0 && col < width",
		tests: []hiddenTest{
			boolTest(true, 1, 4, 2, 5), boolTest(false, 4, 1, 2, 5),
			boolTest(false, -1, 0, 2, 5), boolTest(false, 0, -1, 2, 5),
			boolTest(false, 0, 5, 2, 5), boolTest(false, 2, 0, 2, 5),
			boolTest(false, 0, 0, 0, 5), boolTest(false, 0, 0, 5, 0),
			boolTest(true, 4, 1, 5, 2),
		},
	},
	{
		path: "telemetry/bucket.go", packageName: "telemetry", function: "BucketStart",
		parameters: []string{"timestamp", "width"}, returnType: "int64",
		issue: "Return the greatest integer multiple of positive width that is less than or equal to timestamp. Timestamps can be negative (before epoch zero), with magnitude at most 1000000. Width is at most 1000000.",
		bug:   "timestamp / width * width",
		fix:   "timestamp - ((timestamp % width + width) % width)",
		tests: []hiddenTest{
			intTest(0, 0, 10), intTest(10, 19, 10), intTest(20, 20, 10),
			intTest(-10, -1, 10), intTest(-10, -10, 10), intTest(-20, -11, 10),
			intTest(-1, -1, 1), intTest(-1000000, -999999, 1000000),
		},
	},
}
