// Package study validates and summarizes the moderated usability worksheets
// shared by the offline study command and the local evidence scorecard.
package study

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"llmr.local/internal/strictjson"
)

const studyVersion = 1
const MaxBytes = 1 << 20

var studyToolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_. -]{0,63}$`)
var studyTasks = []string{"connect", "explain_destination", "private_endpoint", "outage_recovery", "undo"}

type Worksheet struct {
	Version      int           `json:"version"`
	Seed         uint64        `json:"seed"`
	Compare      string        `json:"compare"`
	Surface      string        `json:"surface"`
	Participants []Participant `json:"participants"`
}

type Participant struct {
	ID      string  `json:"id"`
	Surface string  `json:"surface"`
	Visits  []Visit `json:"visits"`
}

type Visit struct {
	Tool        string      `json:"tool"`
	Role        string      `json:"role"`
	TaskOrder   []string    `json:"task_order"`
	Observation Observation `json:"observation"`
}

type Observation struct {
	Status                 *string  `json:"status"`
	SetupVerified          *bool    `json:"setup_verified"`
	ConnectSeconds         *float64 `json:"connect_seconds"`
	ExplainDestinationSecs *float64 `json:"explain_destination_seconds"`
	PrivateEndpointSeconds *float64 `json:"private_endpoint_seconds"`
	OutageRecoverySeconds  *float64 `json:"outage_recovery_seconds"`
	UndoSeconds            *float64 `json:"undo_seconds"`
	AssistanceTask         *string  `json:"assistance_task"`
	WrongDestination       *bool    `json:"wrong_destination"`
	IncorrectRestore       *bool    `json:"incorrect_restore"`
}

func Plan(count int, seed uint64, compare, surface string) (Worksheet, error) {
	if !studyToolName.MatchString(compare) || strings.TrimSpace(compare) != compare || strings.EqualFold(compare, "LLMR") {
		return Worksheet{}, errors.New("provide a distinct comparator tool label (1–64 letters, digits, spaces, dots, underscores or hyphens)")
	}
	surfaces := []string{surface}
	switch surface {
	case "both":
		surfaces = []string{"windows", "headless"}
	case "windows", "headless":
	default:
		return Worksheet{}, errors.New("surface must be windows or headless, or omit it for both")
	}
	if count < 2*len(surfaces) || count > 200 || count%(2*len(surfaces)) != 0 {
		return Worksheet{}, errors.New("participants must be 4–200 in multiples of four for both surfaces or 2–200 in even numbers for one")
	}
	// Regenerate the complete randomized design from its recorded seed. Assign equal
	// numbers to each surface/tool order before shuffling enrollment slots.
	rng := rand.New(rand.NewPCG(seed, 0xb014a9da6df51c52))
	worksheet := Worksheet{Version: studyVersion, Seed: seed, Compare: compare, Surface: surface}
	for _, assignedSurface := range surfaces {
		for i := 0; i < count/len(surfaces); i++ {
			tools := []string{"LLMR", compare}
			if i%2 == 1 {
				tools[0], tools[1] = tools[1], tools[0]
			}
			participant := Participant{Surface: assignedSurface}
			for j, tool := range tools {
				role := "first_time"
				if j == 1 {
					role = "repeat"
				}
				participant.Visits = append(participant.Visits, Visit{
					Tool: tool, Role: role, TaskOrder: append([]string(nil), studyTasks...),
				})
			}
			worksheet.Participants = append(worksheet.Participants, participant)
		}
	}
	rng.Shuffle(count, func(i, j int) {
		worksheet.Participants[i], worksheet.Participants[j] = worksheet.Participants[j], worksheet.Participants[i]
	})
	for i := range worksheet.Participants {
		worksheet.Participants[i].ID = fmt.Sprintf("%016x%016x", rng.Uint64(), rng.Uint64())
	}
	return worksheet, nil
}

func Parse(data []byte) (Worksheet, error) {
	if len(data) > MaxBytes {
		return Worksheet{}, errors.New("worksheet exceeds 1 MiB limit")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(data) {
		return Worksheet{}, errors.New("save the worksheet as UTF-8 JSON")
	}
	var worksheet Worksheet
	if err := strictjson.Decode(data, &worksheet); err != nil {
		return Worksheet{}, errors.New("invalid worksheet JSON. Check field names, duplicates and types")
	}
	return worksheet, validateStudyWorksheet(worksheet)
}

func validateStudyWorksheet(worksheet Worksheet) error {
	if worksheet.Version != studyVersion {
		return errors.New("unsupported study worksheet version")
	}
	expected, err := Plan(len(worksheet.Participants), worksheet.Seed, worksheet.Compare, worksheet.Surface)
	if err != nil {
		return err
	}
	for i, participant := range worksheet.Participants {
		planned := expected.Participants[i]
		if participant.ID != planned.ID || participant.Surface != planned.Surface || len(participant.Visits) != len(planned.Visits) {
			return fmt.Errorf("participant slot %d differs from the planned assignment", i+1)
		}
		for j, visit := range participant.Visits {
			assigned := planned.Visits[j]
			if visit.Tool != assigned.Tool || visit.Role != assigned.Role || !reflect.DeepEqual(visit.TaskOrder, assigned.TaskOrder) {
				return fmt.Errorf("participant slot %d visit %d differs from the planned tool, role or task order", i+1, j+1)
			}
			if err := validateStudyObservation(visit.Observation); err != nil {
				return fmt.Errorf("participant slot %d visit %d: %w", i+1, j+1, err)
			}
		}
	}
	return nil
}

func validateStudyObservation(ob Observation) error {
	if ob.Status != nil && *ob.Status != "completed" && *ob.Status != "incomplete" && *ob.Status != "abandoned" {
		return errors.New("status must be completed, incomplete, abandoned or null")
	}
	if ob.AssistanceTask != nil {
		valid := *ob.AssistanceTask == "none"
		for _, task := range studyTasks {
			valid = valid || *ob.AssistanceTask == task
		}
		if !valid {
			return errors.New("assistance_task must be none, a planned task or null")
		}
	}
	previous := 0.0
	for _, seconds := range ob.times() {
		if seconds != nil {
			if *seconds < previous || *seconds > 24*60*60 {
				return errors.New("cumulative timestamps must be nonnegative, nondecreasing and at most 86400 seconds")
			}
			previous = *seconds
		}
	}
	return nil
}

func (ob Observation) times() []*float64 {
	return []*float64{ob.ConnectSeconds, ob.ExplainDestinationSecs, ob.PrivateEndpointSeconds, ob.OutageRecoverySeconds, ob.UndoSeconds}
}

type Summary struct {
	RecordedVisits int          `json:"visits_with_observations"`
	Version        int          `json:"version"`
	Seed           uint64       `json:"seed"`
	Compare        string       `json:"compare"`
	Participants   int          `json:"participants"`
	Notice         string       `json:"notice"`
	Groups         []Group      `json:"groups"`
	Comparisons    []Comparison `json:"comparisons"`
}

// Task durations are within-visit differences, never a subtraction of two
// medians. An unobserved milestone leaves both neighboring durations unknown.
type TaskTiming struct {
	Task          string   `json:"task"`
	N             int      `json:"n"`
	MedianSeconds *float64 `json:"median_seconds"`
}

type Group struct {
	StepTimes                     []TaskTiming   `json:"step_times"`
	Surface                       string         `json:"surface"`
	Tool                          string         `json:"tool"`
	Role                          string         `json:"role"`
	Assigned                      int            `json:"assigned"`
	ReportedComplete              int            `json:"reported_complete"`
	VerifiedComplete              int            `json:"verified_complete"`
	UnverifiedComplete            int            `json:"unverified_complete"`
	KnownFailures                 int            `json:"known_failures"`
	Incomplete                    int            `json:"incomplete"`
	Abandoned                     int            `json:"abandoned"`
	WrongDestination              int            `json:"wrong_destination"`
	IncorrectRestore              int            `json:"incorrect_restore"`
	SetupUnverified               int            `json:"setup_unverified"`
	Assisted                      int            `json:"assisted"`
	AssistanceByTask              map[string]int `json:"assistance_by_task"`
	MissingEvidenceVisits         int            `json:"missing_evidence_visits"`
	MissingFields                 map[string]int `json:"missing_fields"`
	UnaidedFiveMinute             int            `json:"unaided_connect_explain_within_five_minutes"`
	UnaidedFiveMinuteRate         float64        `json:"unaided_connect_explain_rate"`
	FirstConnectMedianSeconds     *float64       `json:"first_connect_median_seconds"`
	FirstConnectMedianN           int            `json:"first_connect_median_n"`
	CompleteExerciseMedianSeconds *float64       `json:"complete_exercise_median_seconds"`
	CompleteExerciseMedianN       int            `json:"complete_exercise_median_n"`
}

type Comparison struct {
	Surface                 string   `json:"surface"`
	Role                    string   `json:"role"`
	Comparator              string   `json:"comparator"`
	MedianSavingPercent     *float64 `json:"median_completion_saving_percent"`
	Target25PercentObserved *bool    `json:"target_25_percent_observed"`
	Reason                  string   `json:"reason"`
}

func Summarize(worksheet Worksheet) Summary {
	report := Summary{
		Version: worksheet.Version, Seed: worksheet.Seed, Compare: worksheet.Compare,
		Participants: len(worksheet.Participants),
		Notice:       "Descriptive observations from a moderated study. Assigned denominators include missing and unsuccessful visits. No promotion or superiority conclusion is established.",
	}
	for _, surface := range []string{"windows", "headless"} {
		if worksheet.Surface != "both" && worksheet.Surface != surface {
			continue
		}
		for _, role := range []string{"first_time", "repeat"} {
			var groups []Group
			for _, tool := range []string{"LLMR", worksheet.Compare} {
				group := Group{Surface: surface, Role: role, Tool: tool, MissingFields: map[string]int{}, AssistanceByTask: map[string]int{}}
				var completeTimes []float64
				stepTimes := make([][]float64, len(studyTasks))
				for _, participant := range worksheet.Participants {
					if participant.Surface != surface {
						continue
					}
					for _, visit := range participant.Visits {
						if visit.Tool == tool && visit.Role == role {
							if visit.Observation != (Observation{}) {
								report.RecordedVisits++
							}
							group.addObservation(visit.Observation, stepTimes, &completeTimes)
						}
					}
				}
				for i, times := range stepTimes {
					group.StepTimes = append(group.StepTimes, TaskTiming{Task: studyTasks[i], N: len(times), MedianSeconds: studyMedian(times)})
				}
				group.FirstConnectMedianN = group.StepTimes[0].N
				group.FirstConnectMedianSeconds = group.StepTimes[0].MedianSeconds
				group.CompleteExerciseMedianN = len(completeTimes)
				group.CompleteExerciseMedianSeconds = studyMedian(completeTimes)
				group.UnaidedFiveMinuteRate = float64(group.UnaidedFiveMinute) / float64(group.Assigned)
				groups = append(groups, group)
			}
			report.Groups = append(report.Groups, groups...)
			report.Comparisons = append(report.Comparisons, compareStudyTiming(groups[0], groups[1]))
		}
	}
	if report.RecordedVisits == 0 {
		report.Notice = "Blank worksheet. No visits have been observed. All timing and completion results are unobserved."
	}
	return report
}

func (g *Group) addObservation(ob Observation, stepTimes [][]float64, completeTimes *[]float64) {
	g.Assigned++
	missing := false
	for field, absent := range map[string]bool{
		"status": ob.Status == nil, "setup_verified": ob.SetupVerified == nil,
		"connect_seconds": ob.ConnectSeconds == nil, "explain_destination_seconds": ob.ExplainDestinationSecs == nil,
		"private_endpoint_seconds": ob.PrivateEndpointSeconds == nil, "outage_recovery_seconds": ob.OutageRecoverySeconds == nil,
		"undo_seconds": ob.UndoSeconds == nil, "assistance_task": ob.AssistanceTask == nil,
		"wrong_destination": ob.WrongDestination == nil, "incorrect_restore": ob.IncorrectRestore == nil,
	} {
		if absent {
			g.MissingFields[field]++
			missing = true
		}
	}
	if missing {
		g.MissingEvidenceVisits++
	}
	setupOK := ob.SetupVerified != nil && *ob.SetupVerified
	if !setupOK {
		g.SetupUnverified++
	}
	wrong := ob.WrongDestination != nil && *ob.WrongDestination
	restore := ob.IncorrectRestore != nil && *ob.IncorrectRestore
	if wrong {
		g.WrongDestination++
	}
	if restore {
		g.IncorrectRestore++
	}
	if ob.AssistanceTask != nil && *ob.AssistanceTask != "none" {
		g.Assisted++
		g.AssistanceByTask[*ob.AssistanceTask]++
	}
	if ob.Status != nil {
		switch *ob.Status {
		case "completed":
			g.ReportedComplete++
			if !missing && setupOK && !wrong && !restore {
				g.VerifiedComplete++
				*completeTimes = append(*completeTimes, *ob.UndoSeconds)
			} else {
				g.UnverifiedComplete++
			}
		case "incomplete":
			g.Incomplete++
		case "abandoned":
			g.Abandoned++
		}
	}
	if wrong || restore || (ob.Status != nil && *ob.Status != "completed") {
		g.KnownFailures++
	}
	if setupOK && ob.WrongDestination != nil && !wrong {
		zero := 0.0
		previous := &zero
		for i, seconds := range ob.times() {
			if previous != nil && seconds != nil && (studyTasks[i] != "undo" || ob.IncorrectRestore != nil && !restore) {
				stepTimes[i] = append(stepTimes[i], *seconds-*previous)
			}
			previous = seconds
		}
		if ob.ConnectSeconds != nil && ob.ExplainDestinationSecs != nil && *ob.ExplainDestinationSecs <= 300 && ob.AssistanceTask != nil {
			switch *ob.AssistanceTask {
			case "none", "private_endpoint", "outage_recovery", "undo":
				g.UnaidedFiveMinute++
			}
		}
	}
}

func studyMedian(values []float64) *float64 {
	if len(values) == 0 {
		return nil
	}
	sort.Float64s(values)
	n := len(values)
	median := values[n/2]
	if n%2 == 0 {
		median = (values[n/2-1] + median) / 2
	}
	return &median
}

func compareStudyTiming(llmr, other Group) Comparison {
	out := Comparison{Surface: llmr.Surface, Role: llmr.Role, Comparator: other.Tool}
	// A speed result on successful visits alone can be biased by slower failures
	// and missing evidence. Require fully observed, error-free, unassisted completion
	// from every assigned participant; keep other medians as descriptive coverage.
	for _, group := range []Group{llmr, other} {
		if group.VerifiedComplete != group.Assigned || group.Assisted != 0 {
			out.Reason = "Comparison withheld until every assigned visit has verified, error-free, unassisted completion."
			return out
		}
	}
	if llmr.Assigned != other.Assigned || other.CompleteExerciseMedianSeconds == nil || *other.CompleteExerciseMedianSeconds == 0 {
		out.Reason = "Comparison withheld until groups match and the comparator median is positive."
		return out
	}
	saving := 100 * (1 - *llmr.CompleteExerciseMedianSeconds / *other.CompleteExerciseMedianSeconds)
	if math.IsInf(saving, 0) {
		out.Reason = "Comparison withheld because the comparator time is too small."
		return out
	}
	target := saving >= 25
	out.MedianSavingPercent = &saving
	out.Target25PercentObserved = &target
	out.Reason = "Observed median difference only, without uncertainty bounds or qualification against other competitors."
	return out
}
