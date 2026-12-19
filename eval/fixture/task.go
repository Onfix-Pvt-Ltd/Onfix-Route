// Package fixture separates public model inputs from private grading material.
package fixture

type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Only Messages is sent upstream. Example and Wrong drive offline controls.
type Task struct {
	ID, Family     string
	Messages       []Message
	Example, Wrong string
	Grade          func(string) error
	Fault          string
	RequiredTool   string
}
