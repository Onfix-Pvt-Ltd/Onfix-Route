package command

import (
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"llmr.local/internal/study"
	"math"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
)

const studyHelp = `LLMR  ·  Moderated usability study (local only)

  llmr study plan -participants 8 -compare Other [-seed N] [-surface windows|headless] [-out FILE]
  llmr study summary -file completed.json [-json]

Plan prints an editable JSON worksheet. Use -out to save a new file safely.
By default the plan assigns equal numbers to both surfaces.
Use 4–200 participants in multiples of four for both surfaces, or 2–200 in even
numbers for one surface. The recorded seed reproduces assignments and anonymous IDs.
Recruit first-time users of both tools and assign worksheets before starting.
Use clean, isolated installs with a verified working model. Freeze comparable versions,
settings, hardware, limits, and fixtures before enrollment, and keep them in your local protocol.
Reset the environment for every visit. The second visit uses the other tool with the
same task order. Give identical prompts, task limits and help rules on both tools.

Run these tasks in order.
  connect              Connect the client and verify a working model response.
  explain_destination  Correctly identify and explain the actual model destination.
  private_endpoint     Add and successfully use a private test endpoint.
  outage_recovery      Recover from the same induced outage using the allowed alternatives.
  undo                 Undo setup and verify the original configuration against the fixture.

Fill only observation fields. Keep all assigned visits, including unstarted visits.
Use cumulative seconds from visit start at each successfully verified milestone
(0 is valid). Leave an unobserved value null. Record the first task needing moderator
help in assistance_task, or "none" when no help was needed. Record any wrong
destination or incorrect restore even if later corrected. Explicit false means observed
and absent. Set setup_verified true only after verifying the matched clean setup.
Set status to completed, incomplete or abandoned when the visit outcome is known.
Do not enter participant names, contact information, transcripts, endpoint URLs, or credentials.
Summary describes observations by surface and visit role. Missing evidence and failures
remain in the assigned denominators, and comparisons never establish promotion or superiority.
`

func runStudy(args []string, w io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		_, err := io.WriteString(w, studyHelp)
		return err
	}
	sub := args[0]
	f := flag.NewFlagSet("llmr study "+sub, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	asJSON := f.Bool("json", false, "output JSON")
	var count int
	var compare, surface, file string
	var seed uint64
	switch sub {
	case "plan":
		f.IntVar(&count, "participants", 0, "assigned participants")
		f.StringVar(&compare, "compare", "", "named comparator")
		f.StringVar(&surface, "surface", "both", "surface")
		f.StringVar(&file, "out", "", "new JSON worksheet")
		f.Uint64Var(&seed, "seed", 0, "assignment seed")
	case "summary":
		f.StringVar(&file, "file", "", "completed worksheet")
	default:
		return errors.New("unknown study command. Run llmr study -h")
	}
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err = io.WriteString(w, studyHelp)
			return err
		}
		return errors.New("check arguments with llmr study -h")
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments. Run llmr study -h")
	}
	if sub == "plan" {
		seedSet := false
		f.Visit(func(option *flag.Flag) { seedSet = seedSet || option.Name == "seed" })
		if !seedSet {
			var random [8]byte
			if _, err := crand.Read(random[:]); err != nil {
				return errors.New("could not generate a random study seed")
			}
			// Keep generated seeds exact through JSON editors using JavaScript numbers.
			seed = binary.LittleEndian.Uint64(random[:]) & ((1 << 53) - 1)
		}
		worksheet, err := study.Plan(count, seed, compare, surface)
		if err != nil {
			return err
		}
		if file != "" {
			dest, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return errors.New("could not create a new worksheet. Choose an unused filename in a writable directory")
			}
			if err := errors.Join(writeComparisonJSON(dest, worksheet), dest.Close()); err != nil {
				return errors.New("could not finish saving the worksheet. Check available space and use a new filename")
			}
			if !*asJSON {
				_, err = fmt.Fprintf(w, "Saved a blank worksheet for %d participants and %d visits in %s\nKeep an original copy. Fill only observation fields. Run llmr study -h for the protocol.\n", count, count*2, file)
				return err
			}
		}
		return writeComparisonJSON(w, worksheet)
	}
	if strings.TrimSpace(file) == "" {
		return errors.New("provide a worksheet with -file")
	}
	worksheet, err := readStudyWorksheet(file)
	if err != nil {
		return err
	}
	report := study.Summarize(worksheet)
	if *asJSON {
		return writeComparisonJSON(w, report)
	}
	return printStudySummary(w, report)
}

func readStudyWorksheet(path string) (study.Worksheet, error) {
	file, err := os.Open(path)
	if err != nil {
		return study.Worksheet{}, errors.New("could not open study worksheet")
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return study.Worksheet{}, errors.New("expected a regular worksheet file")
	}
	data, err := io.ReadAll(io.LimitReader(file, study.MaxBytes+1))
	if err != nil || len(data) > study.MaxBytes {
		return study.Worksheet{}, errors.New("could not read study worksheet within 1 MiB limit")
	}
	return study.Parse(data)
}

func printStudySummary(w io.Writer, report study.Summary) error {
	fmt.Fprintf(w, "LLMR  ·  Moderated usability study\n%s\n%d participants  ·  LLMR vs %s\n\n", report.Notice, report.Participants, report.Compare)
	if report.RecordedVisits == 0 {
		_, err := fmt.Fprintf(w, "Scheduled %d visits across %d groups. Timings unobserved (0).\nComparison withheld until observations are available.\n\nKeep a copy of your original worksheet. Enter each visit in its observation fields.\nRun llmr study -h for instructions, then summarize the completed copy.\n", report.Participants*2, len(report.Groups))
		return err
	}
	fmt.Fprintf(w, "%d of %d assigned visits have at least one observation.\n\n", report.RecordedVisits, report.Participants*2)
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "SURFACE\tROLE\tTOOL\tVERIFIED/ASSIGNED\tUNAIDED <=5m\tCONNECT MEDIAN (n)\tEXERCISE MEDIAN (n)")
	for _, g := range report.Groups {
		fmt.Fprintf(t, "%s\t%s\t%s\t%d/%d\t%d/%d (%.1f%%)\t%s\t%s\n",
			g.Surface, g.Role, g.Tool, g.VerifiedComplete, g.Assigned, g.UnaidedFiveMinute, g.Assigned, 100*g.UnaidedFiveMinuteRate,
			studyMedianLabel(g.FirstConnectMedianSeconds, g.FirstConnectMedianN), studyMedianLabel(g.CompleteExerciseMedianSeconds, g.CompleteExerciseMedianN))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w, "\nAim for a first connection in under 120s at the median. At least 90% should connect and explain unaided within 300s.")
	fmt.Fprintln(w, "Each median shows its observation count in parentheses. Verify every restore before any timing comparison.")
	fmt.Fprintln(w, "\nTime spent on each step · observed medians in seconds (n), including assisted steps")
	t = tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(t, "SURFACE\tROLE\tTOOL\tCONNECT\tEXPLAIN\tPRIVATE\tRECOVER\tUNDO")
	for _, g := range report.Groups {
		fmt.Fprintf(t, "%s\t%s\t%s", g.Surface, g.Role, g.Tool)
		for _, step := range g.StepTimes {
			if step.N == 0 {
				fmt.Fprint(t, "\t—")
			} else {
				fmt.Fprintf(t, "\t%s", studyMedianLabel(step.MedianSeconds, step.N))
			}
		}
		fmt.Fprintln(t)
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, g := range report.Groups {
		if g.VerifiedComplete == g.Assigned && g.Assisted == 0 {
			continue
		}
		fmt.Fprintf(w, "\n%s / %s / %s  ·  failures %d, abandoned %d, incomplete %d, reported complete %d (unverified %d), wrong destination %d, incorrect restore %d, setup unverified %d, assisted %d, visits with missing evidence %d\n",
			g.Surface, g.Role, g.Tool, g.KnownFailures, g.Abandoned, g.Incomplete, g.ReportedComplete, g.UnverifiedComplete,
			g.WrongDestination, g.IncorrectRestore, g.SetupUnverified, g.Assisted, g.MissingEvidenceVisits)
		printStudyCounts(w, "Missing fields", g.MissingFields)
		printStudyCounts(w, "First assistance by task", g.AssistanceByTask)
	}
	for _, comparison := range report.Comparisons {
		fmt.Fprintf(w, "\n%s / %s vs %s  ·  %s", comparison.Surface, comparison.Role, comparison.Comparator, comparison.Reason)
		if comparison.MedianSavingPercent != nil {
			delta := *comparison.MedianSavingPercent
			direction := "less"
			if delta < 0 {
				direction = "more"
			}
			if delta == 0 {
				fmt.Fprint(w, " Both medians were equal.")
			} else {
				fmt.Fprintf(w, " LLMR took %.1f%% %s time at the median (target 25%% less).", math.Abs(delta), direction)
			}
		}
		fmt.Fprintln(w)
	}
	return nil
}

func printStudyCounts(w io.Writer, title string, counts map[string]int) {
	if len(counts) == 0 {
		return
	}
	fields := make([]string, 0, len(counts))
	for field := range counts {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	fmt.Fprintf(w, "  %s  ", title)
	for _, field := range fields {
		fmt.Fprintf(w, " %s=%d", field, counts[field])
	}
	fmt.Fprintln(w)
}

func studyMedianLabel(seconds *float64, n int) string {
	if seconds == nil {
		return "unobserved (0)"
	}
	return fmt.Sprintf("%.1fs (%d)", *seconds, n)
}
