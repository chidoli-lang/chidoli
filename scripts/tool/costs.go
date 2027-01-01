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

const reportCost = `(?:; cost ([0-9]+|missing) s, ([0-9]+|missing) `

var (
	// Without the cost, as before #1388, or with it.
	reportTally  = regexp.MustCompile(`^Tally: (?:tier ([DMH])|(decision review)), (round [1-9][0-9]*|extra review), (` + reviewer + `): ` + count + ` blocking, ` + count + ` non-blocking, ` + count + ` nit;(.*?)(?:; alone ` + count + `)?` + reportCost + `tokens)?$`)
	reportFaults = regexp.MustCompile(`^Faults:\s+` + count + `\s+tried,\s+` + count + `\s+noticed\b(?:,\s+` + count + `\s+not\b)?(.*?)` + reportCost + `s of computing)?(?:; later: .*)?$`)
	oddResult    = regexp.MustCompile(`[0-9]\s+not\b`)
)

// share divides a cost by a number of findings. It adds up only reviews that
// say both, so "missing" (none says both) differs from "none" (they found 0).
type share struct{ cost, found, reviews int }

func (s *share) add(cost, found string) {
	c, err := strconv.Atoi(cost)
	if err != nil {
		return
	}
	if n, err := strconv.Atoi(found); err == nil {
		s.cost += c
		s.found += n
		s.reviews++
	}
}

// each is the cost for each finding, total the whole cost. Both say how many
// of the reviews they are from, if not from all.
func (s share) each(of int) string {
	if s.reviews > 0 && s.found == 0 {
		return "none" + s.part(of)
	}
	return s.over(max(1, s.found), of)
}

func (s share) total(of int) string { return s.over(1, of) }

func (s share) over(n, of int) string {
	if s.reviews == 0 {
		return "missing"
	}
	return strconv.Itoa((s.cost+n/2)/n) + s.part(of)
}

func (s share) part(of int) string {
	if s.reviews == of {
		return ""
	}
	return fmt.Sprintf(" (%d of %d)", s.reviews, of)
}

// costRow adds up the reviews of one kind.
type costRow struct {
	reviews, blocking, others int
	alone                     share // the findings no other reviewer had; its cost is not used
	seconds, tokens           findingCost
}

type findingCost struct{ blocking, others, all, alone share }

func (c *findingCost) add(cost string, blocking, others int, alone string) {
	c.blocking.add(cost, strconv.Itoa(blocking))
	c.others.add(cost, strconv.Itoa(others))
	c.all.add(cost, strconv.Itoa(blocking+others))
	c.alone.add(cost, alone)
}

func (c findingCost) cells(reviews int) string {
	n := c.all.reviews // the total says how many of all
	return strings.Join([]string{c.all.total(reviews), c.blocking.each(n), c.others.each(n), c.all.each(n), c.alone.each(n)}, " | ")
}

func (r costRow) aloneCell() string {
	if r.alone.reviews == 0 {
		return "missing"
	}
	return strconv.Itoa(r.alone.found) + r.alone.part(r.reviews)
}

// trialSum adds up series of trials of one kind: by hand or at night.
type trialSum struct {
	series, tried, noticed, not int
	seconds, computing          struct{ tried, not, gaps share }
}

func (s *trialSum) add(tried, noticed int, seconds, computing, gaps string) {
	s.series++
	s.tried += tried
	s.noticed += noticed
	s.not += tried - noticed
	for _, c := range []struct {
		to   *struct{ tried, not, gaps share }
		cost string
	}{{&s.seconds, seconds}, {&s.computing, computing}} {
		c.to.tried.add(c.cost, strconv.Itoa(tried))
		c.to.not.add(c.cost, strconv.Itoa(tried-noticed))
		c.to.gaps.add(c.cost, gaps)
	}
}

// nightRun is the line of one run of trials at night. judged has what
// followed from the faults not noticed, by the order in the line: missing
// tests, equivalent, outside the rules, open. It is nil in a line from before
// #1388.
type nightRun struct {
	tried, noticed     int
	judged             []int
	seconds, computing string
	said               time.Time // when the line was written
}

// add takes a line on a run into account: the last one counts, but one
// without what followed never replaces one with it.
func (r nightRun) add(line nightRun) nightRun {
	replaces := !line.said.Before(r.said)
	if (line.judged == nil) != (r.judged == nil) {
		replaces = line.judged != nil
	}
	if replaces {
		return line
	}
	return r
}

// runDate is the time at which a run was made. An attempt started again keeps
// it. It is false if GitHub knows no such run.
func runDate(src gateSource, run string) (time.Time, bool, error) {
	data, err := src.get("actions/runs/"+run, false)
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, fmt.Errorf("run %s: %w", run, err)
	}
	var r struct {
		Created time.Time `json:"created_at"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return time.Time{}, false, fmt.Errorf("run %s: %w", run, err)
	}
	if r.Created.IsZero() {
		return time.Time{}, false, fmt.Errorf("run %s has no date", run)
	}
	return r.Created, true, nil
}

// costReport reads the comments of the App from <from> until <to>. A run of
// trials at night belongs to the period in which it ran, whenever a comment
// says what it found or what followed. So its cost is in one report only.
func costReport(src gateSource, from, to time.Time, out io.Writer) error {
	// GitHub leaves out what was changed in the second that it is given.
	data, err := src.get("issues/comments?per_page=100&since="+from.UTC().Add(-time.Second).Format(time.RFC3339), true)
	if err != nil {
		return err
	}
	rows := map[string]*costRow{}
	var unread int
	var hand trialSum
	nights := map[string]nightRun{}
	said := map[string]bool{} // whether a line on the run was written in the period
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
			if c.User.Login != "chidoli-agents[bot]" || c.Created.Before(from) {
				continue
			}
			in := c.Created.Before(to)
			for _, line := range strings.Split(strings.ReplaceAll(c.Body, "\r", ""), "\n") {
				if !in && !aboutRun(line) {
					continue // after the period only what is said on its runs counts
				}
				if m := reportTally.FindStringSubmatch(line); m != nil {
					kind, n := m[2], atoiAll(m[5:8])
					alone, err := strconv.Atoi(m[9])
					if err == nil && alone > n[0]+n[1]+n[2] || strings.Contains(m[8], "alone") {
						unread++
						continue
					}
					if kind == "" {
						kind = "tier " + m[1]
					}
					key := kind + ", " + m[3] + " | " + m[4]
					if rows[key] == nil {
						rows[key] = &costRow{}
					}
					r := rows[key]
					r.reviews++
					r.blocking += n[0]
					r.others += n[1] + n[2]
					r.alone.add("0", m[9])
					r.seconds.add(m[10], n[0], n[1]+n[2], m[9])
					r.tokens.add(m[11], n[0], n[1]+n[2], m[9])
				} else if m := nightLine.FindStringSubmatch(line); m != nil {
					if checkTrials(line) != nil {
						if in {
							unread++
						}
						continue
					}
					n := atoiAll(m[2:9])
					nights[m[1]] = nights[m[1]].add(nightRun{n[0], n[1], n[3:7], m[9], m[10], c.Created})
					said[m[1]] = said[m[1]] || in
				} else if m := reportFaults.FindStringSubmatch(line); m != nil {
					n := atoiAll(m[1:4])
					if n[1] > n[0] || m[3] != "" && n[1]+n[2] != n[0] || oddResult.MatchString(m[4]) {
						if in {
							unread++
						}
					} else if run := ofRun.FindStringSubmatch(m[4]); run != nil {
						nights[run[1]] = nights[run[1]].add(nightRun{n[0], n[1], nil, m[5], m[6], c.Created})
						said[run[1]] = said[run[1]] || in
					} else {
						hand.add(n[0], n[1], m[5], m[6], "")
					}
				} else if strings.HasPrefix(line, "Tally: ") && !copilotTally.MatchString(line) || trialsLike.MatchString(line) {
					unread++
				}
			}
		}
	}
	before := map[string]nightRun{} // runs from before the period, with a line in it
	var unknown []string
	for _, run := range slices.Sorted(maps.Keys(nights)) {
		made, known, err := runDate(src, run)
		if err != nil {
			return err
		}
		if !made.Before(from) && made.Before(to) {
			continue
		}
		if said[run] && !known {
			unknown = append(unknown, run)
		} else if said[run] {
			before[run] = nights[run]
		}
		delete(nights, run)
	}
	keys := slices.Sorted(maps.Keys(rows))
	fmt.Fprint(out, "| Review | Reviewer | Reviews | Blocking | Other | Alone |\n| --- | --- | ---: | ---: | ---: | ---: |\n")
	for _, k := range keys {
		r := rows[k]
		fmt.Fprintf(out, "| %s | %d | %d | %d | %s |\n", k, r.reviews, r.blocking, r.others, r.aloneCell())
	}
	for _, unit := range []string{"Seconds", "Tokens"} {
		fmt.Fprintf(out, "\n| %s | Reviewer | In all | for each blocking | for each other | for each finding | for each alone |\n| --- | --- | ---: | ---: | ---: | ---: | ---: |\n", unit)
		for _, k := range keys {
			c := rows[k].seconds
			if unit == "Tokens" {
				c = rows[k].tokens
			}
			fmt.Fprintf(out, "| %s | %s |\n", k, c.cells(rows[k].reviews))
		}
	}
	writeTrials(hand, nights, out)
	writeBefore(before, out)
	if len(unknown) > 0 {
		fmt.Fprintf(out, "\nRuns at night that GitHub does not know, in no sum: %s.\n", strings.Join(unknown, ", "))
	}
	fmt.Fprintf(out, "\nLines that could not be read: %d.\n", unread)
	return nil
}

// aboutRun says whether a line is on a run of trials at night.
func aboutRun(line string) bool {
	m := reportFaults.FindStringSubmatch(line)
	return nightLine.MatchString(line) || m != nil && ofRun.MatchString(m[4])
}

// writeBefore lists the runs of earlier periods on which this one has a line.
// It has neither their faults tried nor their cost: those are in the report of
// the period in which they ran, which then also has what followed.
func writeBefore(runs map[string]nightRun, out io.Writer) {
	if len(runs) == 0 {
		return
	}
	fmt.Fprint(out, "\n| Run from before this time, in no sum here | Missing test | Equivalent | Outside the rules | Open |\n| --- | ---: | ---: | ---: | ---: |\n")
	for _, run := range slices.Sorted(maps.Keys(runs)) {
		if j := runs[run].judged; j != nil {
			fmt.Fprintf(out, "| %s | %d | %d | %d | %d |\n", run, j[0], j[1], j[2], j[3])
		} else {
			fmt.Fprintf(out, "| %s | missing | missing | missing | missing |\n", run)
		}
	}
	fmt.Fprint(out, "\nThe report of the time in which they ran has their cost; print it again, since it changed.\n")
}

// writeTrials keeps the trials by hand and those at night apart. At night
// chance picks the faults, so one that no test notices may change no meaning,
// or nothing that a rule covers: only the missing tests count as a result.
func writeTrials(hand trialSum, nights map[string]nightRun, out io.Writer) {
	var night trialSum
	var judged [4]int
	notJudged := 0
	for _, r := range nights {
		gaps := ""
		if r.judged == nil {
			notJudged += r.tried - r.noticed
		} else {
			for i, n := range r.judged {
				judged[i] += n
			}
			if r.judged[3] == 0 { // with open ones its missing tests are not known
				gaps = strconv.Itoa(r.judged[0])
			}
		}
		if r.tried == r.noticed {
			gaps = "0" // also in an old line: nothing was left to judge
		}
		night.add(r.tried, r.noticed, r.seconds, r.computing, gaps)
	}
	fmt.Fprintf(out, "\n| Trials of faults | By hand | At night |\n| --- | ---: | ---: |\n| Series | %d | %d |\n| Tried | %d | %d |\n| Noticed | %d | %d |\n| Not noticed | %d | %d |\n",
		hand.series, night.series, hand.tried, night.tried, hand.noticed, night.noticed, hand.not, night.not)
	fmt.Fprintf(out, "\n| Not noticed at night | Faults |\n| --- | ---: |\n| Missing test | %d |\n| Equivalent | %d |\n| Outside the rules | %d |\n| Open | %d |\n| Not recorded | %d |\n",
		judged[0], judged[1], judged[2], judged[3], notJudged)
	fmt.Fprintf(out, "\n| Cost of the trials by hand | In all | for each tried | for each not noticed |\n| --- | ---: | ---: | ---: |\n| Seconds | %s | %s | %s |\n| Seconds of computing | %s | %s | %s |\n",
		hand.seconds.tried.total(hand.series), hand.seconds.tried.each(hand.seconds.tried.reviews), hand.seconds.not.each(hand.seconds.tried.reviews),
		hand.computing.tried.total(hand.series), hand.computing.tried.each(hand.computing.tried.reviews), hand.computing.not.each(hand.computing.tried.reviews))
	fmt.Fprintf(out, "\n| Cost of the trials at night | In all | for each tried | for each missing test |\n| --- | ---: | ---: | ---: |\n| Seconds | %s | %s | %s |\n| Seconds of computing | %s | %s | %s |\n",
		night.seconds.tried.total(night.series), night.seconds.tried.each(night.seconds.tried.reviews), night.seconds.gaps.each(night.seconds.tried.reviews),
		night.computing.tried.total(night.series), night.computing.tried.each(night.computing.tried.reviews), night.computing.gaps.each(night.computing.tried.reviews))
}

func atoiAll(s []string) []int {
	n := make([]int, len(s))
	for i := range s {
		n[i], _ = strconv.Atoi(s[i]) // the expression let only digits, or nothing, through
	}
	return n
}
