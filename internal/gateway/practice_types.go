package gateway

// PracticeState is a bounded, credential-free view of one disposable exercise.
// A report remains available to the user after the sandbox has closed.
type PracticeState struct {
	ID          string           `json:"id,omitempty"`
	Revision    int              `json:"revision"`
	Status      string           `json:"status"`
	Step        string           `json:"step"`
	Title       string           `json:"title"`
	Detail      string           `json:"detail"`
	Options     []PracticeOption `json:"options"`
	Message     string           `json:"message,omitempty"`
	Hint        string           `json:"hint,omitempty"`
	Preview     string           `json:"preview,omitempty"`
	Destination string           `json:"destination"`
	Connected   bool             `json:"connected"`
	BackupReady bool             `json:"backup_ready"`
	Outage      bool             `json:"outage"`
	Report      PracticeReport   `json:"report"`
}

type PracticeOption struct {
	Value  string `json:"value"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

type PracticeReport struct {
	Schema       string         `json:"schema"`
	Status       string         `json:"status"`
	ElapsedMS    int64          `json:"elapsed_ms"`
	Restored     bool           `json:"restored"`
	WrongChoices int            `json:"wrong_choices"`
	Hints        int            `json:"hints"`
	Steps        []PracticeStep `json:"steps"`
}

type PracticeStep struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Complete     bool   `json:"complete"`
	ElapsedMS    int64  `json:"elapsed_ms"`
	WrongChoices int    `json:"wrong_choices"`
	HintUsed     bool   `json:"hint_used"`
	Evidence     string `json:"evidence,omitempty"`
}

type PracticeInput struct {
	ID       string `json:"id,omitempty"`
	Revision int    `json:"revision,omitempty"`
	Action   string `json:"action"`
	Choice   string `json:"choice,omitempty"`
}
