package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const costsUsage = `usage: costs runs "<number> <what>" "<agent> <model>" | costs transcript <file.jsonl> [<from> <to>] | costs report <from> <to>`

// costs prints what reviews and trials of faults cost (docs/costs.md).
// Nothing is estimated: what was not measured is "missing".
func costs(args []string, out io.Writer) (int, error) {
	var err error
	switch {
	case len(args) == 3 && args[0] == "runs":
		err = runCost(runLog(), args[1], args[2], out)
	case (len(args) == 2 || len(args) == 4) && args[0] == "transcript":
		from, to := time.Time{}, time.Time{}
		if len(args) == 4 {
			from, to, err = period(args[2], args[3])
		}
		if err == nil {
			err = transcriptCost(args[1], from, to, out)
		}
	case len(args) == 3 && args[0] == "report":
		var from, to time.Time
		if from, to, err = period(args[1], args[2]); err == nil {
			err = costReport(githubRepo("chidoli-lang/chidoli"), from, to, out)
		}
		if err == nil {
			err = runReport(runLog(), from, to, out)
		}
	default:
		err = errors.New(costsUsage)
	}
	if err != nil {
		return 2, err
	}
	return 0, nil
}

func runLog() string {
	if path := os.Getenv("CHIDOLI_RUN_LOG"); path != "" {
		return path
	}
	return filepath.Join(os.Getenv("HOME"), ".local/state/chidoli/runs.tsv")
}

func period(a, b string) (from, to time.Time, err error) {
	if from, err = time.Parse(time.RFC3339, a); err == nil {
		to, err = time.Parse(time.RFC3339, b)
	}
	if err == nil && !from.Before(to) {
		err = fmt.Errorf("%s is not before %s", a, b)
	}
	return from, to, err
}

// amount is a sum of measured values; missing counts those without a value.
type amount struct{ sum, missing int }

func (a *amount) add(s string) {
	if n, err := strconv.Atoi(s); err == nil {
		a.sum += n
	} else {
		a.missing++
	}
}

// String gives no number that is only a part: a sum without a part of it is
// missing.
func (a amount) String() string {
	if a.missing > 0 {
		return "missing"
	}
	return strconv.Itoa(a.sum)
}

// runCost adds up the runs of one agent and model for one review: also those
// that failed, since they were paid for.
func runCost(path, what, who string, out io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var seconds, tokens amount
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 8 && f[7] == what && f[1]+" "+f[2] == who {
			n++
			seconds.add(f[4])
			tokens.add(f[6])
		}
	}
	if n == 0 {
		return fmt.Errorf("no run of %q for %q in %s", who, what, path)
	}
	fmt.Fprintf(out, "; cost %s s, %s tokens\n", seconds, tokens)
	return nil
}

// runReport adds up all runs from <from> until <to>, whatever they were for.
func runReport(path string, from, to time.Time, out io.Writer) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	type row struct {
		runs, failed, unnamed int
		seconds, tokens       amount
	}
	rows := map[string]*row{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 7 {
			continue
		}
		if at, err := time.Parse(time.RFC3339, f[0]); err != nil || at.Before(from) || !at.Before(to) {
			continue
		}
		key := strings.Join(f[1:4], " | ")
		if rows[key] == nil {
			rows[key] = &row{}
		}
		r := rows[key]
		r.runs++
		r.seconds.add(f[4])
		r.tokens.add(f[6])
		if f[5] != "0" {
			r.failed++
		}
		if len(f) < 8 || f[7] == "missing" {
			r.unnamed++
		}
	}
	fmt.Fprint(out, "\n| Agent | Model | Mode | Runs | Failed | For nothing named | Seconds | Tokens | Runs without tokens |\n| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, k := range slices.Sorted(maps.Keys(rows)) {
		r := rows[k]
		tokens := strconv.Itoa(r.tokens.sum)
		if r.tokens.missing == r.runs {
			tokens = "missing"
		}
		fmt.Fprintf(out, "| %s | %d | %d | %d | %d | %s | %d |\n", k, r.runs, r.failed, r.unnamed, r.seconds.sum, tokens, r.tokens.missing)
	}
	return nil
}

// transcriptCost adds up the answers of the model in a transcript of Claude
// Code: input, input written to the cache and output, but not input read from
// the cache. An answer is written in several lines, the last of which counts.
// The time is the period, or without one that from the first line to the last.
// If an answer says no usage, the sum is missing.
func transcriptCost(path string, from, to time.Time, out io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var first, last time.Time
	tokens := map[string]string{}
	r := bufio.NewReader(f)
	for number := 1; ; number++ {
		data, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return err
		}
		end := err == io.EOF
		var l struct {
			Type      string
			Timestamp time.Time
			Message   struct {
				ID    string
				Usage json.RawMessage
			}
		}
		// A line without these fields, or half written, says nothing here.
		if json.Unmarshal(data, &l) == nil && !l.Timestamp.IsZero() && !l.Timestamp.Before(from) && (to.IsZero() || l.Timestamp.Before(to)) {
			if first.IsZero() || l.Timestamp.Before(first) {
				first = l.Timestamp
			}
			if l.Timestamp.After(last) {
				last = l.Timestamp
			}
			if l.Type == "assistant" {
				id := l.Message.ID
				if id == "" {
					id = "line " + strconv.Itoa(number)
				}
				var u struct {
					Input  *int `json:"input_tokens"`
					Write  *int `json:"cache_creation_input_tokens"`
					Output *int `json:"output_tokens"`
				}
				if json.Unmarshal(l.Message.Usage, &u) == nil && u.Input != nil && u.Write != nil && u.Output != nil {
					tokens[id] = strconv.Itoa(*u.Input + *u.Write + *u.Output)
				} else if tokens[id] == "" {
					tokens[id] = "missing"
				}
			}
		}
		if end {
			break
		}
	}
	if len(tokens) == 0 {
		return fmt.Errorf("no answer of a model in %s in that time", path)
	}
	var sum amount
	for _, n := range tokens {
		sum.add(n)
	}
	if !to.IsZero() {
		first, last = from, to
	}
	fmt.Fprintf(out, "; cost %.0f s, %s tokens\n", last.Sub(first).Seconds(), sum)
	return nil
}

var (
	// Without the cost, as before #1388, or with it.
	reportTally  = regexp.MustCompile(`^Tally: (?:tier ([DMH])|(decision review)), (round [1-9][0-9]*|extra review), (` + reviewer + `): ` + count + ` blocking, ` + count + ` non-blocking, ` + count + ` nit;.*?(?:; cost ([0-9]+|missing) s, ([0-9]+|missing) tokens)?$`)
	reportFaults = regexp.MustCompile(`^Faults:\s+` + count + `\s+tried,\s+` + count + `\s+noticed\b(?:,\s+` + count + `\s+not\b)?(.*?)(?:; cost ([0-9]+|missing) s, ([0-9]+|missing) s of computing)?(?:; later: .*)?$`)
	oddResult    = regexp.MustCompile(`[0-9]\s+not\b`)
)

// costRow adds up the reviews of one kind. The findings are counted again
// for the reviews whose cost is known, since only those can be divided.
type costRow struct {
	reviews, blocking, others int
	seconds, tokens           measured
}

type measured struct{ sum, reviews, blocking, findings int }

func (m *measured) add(s string, blocking, findings int) {
	if n, err := strconv.Atoi(s); err == nil {
		m.sum += n
		m.reviews++
		m.blocking += blocking
		m.findings += findings
	}
}

func each(sum, n int) string {
	if n == 0 {
		return "none"
	}
	return strconv.Itoa((sum + n/2) / n)
}

func (m measured) cells(reviews int) string {
	if m.reviews == 0 {
		return "missing | missing | missing"
	}
	total := strconv.Itoa(m.sum)
	if m.reviews < reviews {
		total += fmt.Sprintf(" (%d of %d)", m.reviews, reviews)
	}
	return fmt.Sprintf("%s | %s | %s", total, each(m.sum, m.blocking), each(m.sum, m.findings))
}

// costReport reads the comments of the App from <from> until <to>.
func costReport(src gateSource, from, to time.Time, out io.Writer) error {
	// GitHub leaves out what was changed in the second that it is given.
	data, err := src.get("issues/comments?per_page=100&since="+from.UTC().Add(-time.Second).Format(time.RFC3339), true)
	if err != nil {
		return err
	}
	rows := map[string]*costRow{}
	var series, unread int
	var faults [3]int
	var seconds, computing measured
	d := json.NewDecoder(strings.NewReader(string(data)))
	for {
		var page []struct {
			Body    string
			Created time.Time `json:"created_at"`
			User    struct{ Login string }
		}
		if err := d.Decode(&page); err == io.EOF {
			break
		} else if err != nil {
			return err
		}
		for _, c := range page {
			if c.User.Login != "chidoli-agents[bot]" || c.Created.Before(from) || !c.Created.Before(to) {
				continue
			}
			for _, line := range strings.Split(strings.ReplaceAll(c.Body, "\r", ""), "\n") {
				if m := reportTally.FindStringSubmatch(line); m != nil {
					kind := m[2]
					if kind == "" {
						kind = "tier " + m[1]
					}
					key := kind + ", " + m[3] + " | " + m[4]
					if rows[key] == nil {
						rows[key] = &costRow{}
					}
					r, n := rows[key], atoiAll(m[5:8])
					r.reviews++
					r.blocking += n[0]
					r.others += n[1] + n[2]
					r.seconds.add(m[8], n[0], n[0]+n[1]+n[2])
					r.tokens.add(m[9], n[0], n[0]+n[1]+n[2])
				} else if m := reportFaults.FindStringSubmatch(line); m != nil {
					n := atoiAll(m[1:4])
					if n[1] > n[0] || m[3] != "" && n[1]+n[2] != n[0] || oddResult.MatchString(m[4]) {
						unread++
						continue
					}
					series++
					faults[0] += n[0]
					faults[1] += n[1]
					faults[2] += n[0] - n[1]
					seconds.add(m[5], n[0]-n[1], n[0])
					computing.add(m[6], n[0]-n[1], n[0])
				} else if strings.HasPrefix(line, "Tally: ") && !copilotTally.MatchString(line) || trialsLike.MatchString(line) {
					unread++
				}
			}
		}
	}
	fmt.Fprint(out, "| Review | Reviewer | Reviews | Blocking | Other | Seconds | for each blocking | for each finding | Tokens | for each blocking | for each finding |\n| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |\n")
	for _, k := range slices.Sorted(maps.Keys(rows)) {
		r := rows[k]
		fmt.Fprintf(out, "| %s | %d | %d | %d | %s | %s |\n", k, r.reviews, r.blocking, r.others, r.seconds.cells(r.reviews), r.tokens.cells(r.reviews))
	}
	fmt.Fprintf(out, "\n| Trials of faults | |\n| --- | ---: |\n| Series | %d |\n| Tried | %d |\n| Noticed | %d |\n| Not noticed | %d |\n", series, faults[0], faults[1], faults[2])
	fmt.Fprint(out, "\n| Cost of the trials | In all | for each not noticed | for each tried |\n| --- | ---: | ---: | ---: |\n")
	fmt.Fprintf(out, "| Seconds | %s |\n| Seconds of computing | %s |\n\nLines that could not be read: %d.\n", seconds.cells(series), computing.cells(series), unread)
	return nil
}

func atoiAll(s []string) []int {
	n := make([]int, len(s))
	for i := range s {
		n[i], _ = strconv.Atoi(s[i]) // the expression let only digits, or nothing, through
	}
	return n
}
