// Package whole grades independent, bounded Chat Completions tool loops.
// Its public reports contain measurements and task IDs, never transcripts.
package whole

const Schema = "llmr.tasks.v1"

type Report struct {
	Schema       string  `json:"schema"`
	Simulated    bool    `json:"simulated"`
	FirstMS      int     `json:"first_ms"`
	TotalMS      int     `json:"total_ms"`
	MaxTokens    int     `json:"max_tokens"`
	CapMicro     int64   `json:"cap_micro_usd"`
	CeilingMicro int64   `json:"ceiling_micro_usd"`
	Candidate    Score   `json:"candidate"`
	Baseline     Score   `json:"baseline"`
	Rows         []Pair  `json:"rows"`
	Checks       []Check `json:"checks"`
	Finding      string  `json:"finding"`
	Stopped      string  `json:"stopped,omitempty"`
}

type Score struct {
	Name          string   `json:"name"`
	Tasks         int      `json:"tasks"`
	Correct       int      `json:"correct"`
	OnTime        int      `json:"on_time"`
	Successful    int      `json:"successful"`
	Calls         int      `json:"calls"`
	Edits         int      `json:"edits"`
	TotalUSD      *float64 `json:"total_usd"`
	PerSuccessUSD *float64 `json:"per_success_usd"`
	P95FirstMS    *float64 `json:"p95_first_ms"`
	P95TotalMS    *float64 `json:"p95_total_ms"`
}

type Pair struct {
	Task      string `json:"task"`
	Title     string `json:"title"`
	Family    string `json:"family"`
	Candidate Result `json:"candidate"`
	Baseline  Result `json:"baseline"`
}
type Result struct {
	Status  string   `json:"status"`
	Correct bool     `json:"correct"`
	OnTime  bool     `json:"on_time"`
	Success bool     `json:"success"`
	Edits   int      `json:"edits"`
	FirstMS float64  `json:"first_ms"`
	TotalMS float64  `json:"total_ms"`
	CostUSD *float64 `json:"cost_usd"`
	Turns   []Turn   `json:"turns"`
}
type Turn struct {
	Action   string   `json:"action"`
	FirstMS  float64  `json:"first_ms"`
	TotalMS  float64  `json:"total_ms"`
	Input    int      `json:"input_tokens"`
	Output   int      `json:"output_tokens"`
	CostUSD  *float64 `json:"cost_usd"`
	Complete bool     `json:"complete"`
}

// Checks are separate from scored work. They use only the isolated gateway.
type Check struct {
	ID       string `json:"id"`
	Passed   bool   `json:"passed"`
	Expected string `json:"expected"`
	Result   Result `json:"result"`
}
