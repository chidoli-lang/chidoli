package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func costFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkCosts(t *testing.T, args []string, want, reason string) {
	t.Helper()
	var out strings.Builder
	status, err := costs(args, &out)
	if reason != "" {
		if status != 2 || err == nil || !strings.Contains(err.Error(), reason) {
			t.Errorf("%q: %d, %v, want %q", args, status, err, reason)
		}
	} else if status != 0 || err != nil || out.String() != want {
		t.Errorf("%q: %d, %v\n%s\nwant\n%s", args, status, err, out.String(), want)
	}
}

func TestCostOfRuns(t *testing.T) {
	const run = "2026-12-31T19:00:02Z\tcodex\tm\treview\t"
	t.Setenv("CHIDOLI_RUN_LOG", costFile(t, run+"18\t0\t100\n"+ // from before the last column
		run+"20\t0\t200\t7 round 1\n"+run+"30\t1\t400\t7 round 1\n"+
		run+"40\t0\t800\t7 round 2\n"+run+"50\t0\tmissing\t8 round 1\n"+run+"60\t0\t900\t8 round 1\n"+
		run+"70\t0\t1000\tmissing\n"+
		strings.ReplaceAll(run, "codex\tm", "agy\tg")+"3\t0\t5\t7 round 1\n"+
		strings.ReplaceAll(run, "\tm\t", "\tn\t")+"4\t0\t6\t7 round 1\n"))
	checkCosts(t, []string{"runs", "7 round 1", "agy g"}, "; cost 3 s, 5 tokens\n", "")
	checkCosts(t, []string{"runs", "7 round 1", "codex n"}, "; cost 4 s, 6 tokens\n", "")
	checkCosts(t, []string{"runs", "7 round 1"}, "", "usage")
	checkCosts(t, []string{"runs", "7 round 1", "codex m"}, "; cost 50 s, 600 tokens\n", "") // the failed run too
	checkCosts(t, []string{"runs", "7 round 2", "codex m"}, "; cost 40 s, 800 tokens\n", "")
	checkCosts(t, []string{"runs", "8 round 1", "codex m"}, "; cost 110 s, missing tokens\n", "")
	checkCosts(t, []string{"runs", "9 round 1", "codex m"}, "", "no run of")
	t.Setenv("CHIDOLI_RUN_LOG", "gone")
	checkCosts(t, []string{"runs", "7 round 1", "codex m"}, "", "no such file")
}

func TestCostOfTranscript(t *testing.T) {
	answer := func(minute, id, output string) string {
		return `{"type":"assistant","timestamp":"2026-12-31T10:` + minute + `Z","message":{"id":"` + id + `","usage":{"input_tokens":1,"cache_creation_input_tokens":10,"cache_read_input_tokens":5000,"output_tokens":` + output + "}}}\n"
	}
	user := func(minute string) string {
		return `{"type":"user","timestamp":"2026-12-31T10:` + minute + `Z","message":{"content":"x"}}` + "\n"
	}
	path := costFile(t, `{"type":"summary"}`+"\n"+user("00:00")+answer("00:10", "a", "100")+answer("00:20", "a", "200")+
		user("01:00")+answer("02:00", "b", "300")+user("03:00")+answer("04:00", "c", "400")+`{"type":"assis`)
	// The last line of an answer counts, once, and nothing read from the cache.
	checkCosts(t, []string{"transcript", path}, "; cost 240 s, 933 tokens\n", "")
	const from, to = "2026-12-31T10:01:00Z", "2026-12-31T10:04:00Z"
	checkCosts(t, []string{"transcript", path, from, to}, "; cost 180 s, 311 tokens\n", "") // with the waiting at both ends
	// A sum without a part of it is no sum; a later line of an answer may lack
	// what an earlier one said.
	none := `{"type":"assistant","timestamp":"2026-12-31T10:00:30Z","message":{"id":"a"}}` + "\n"
	for _, left := range []string{"input_tokens", "cache_creation_input_tokens", "output_tokens"} {
		part := strings.Replace(answer("00:30", "a", "1"), `"`+left+`"`, `"x"`, 1)
		checkCosts(t, []string{"transcript", costFile(t, answer("00:10", "b", "1")+part)}, "; cost 20 s, missing tokens\n", "")
	}
	unreadable := answer("00:30", "a", `"unknown"`)
	checkCosts(t, []string{"transcript", costFile(t, answer("00:10", "b", "1")+unreadable)}, "; cost 20 s, missing tokens\n", "")
	undated := strings.Replace(answer("00:30", "c", "1"), `"timestamp"`, `"x"`, 1)
	checkCosts(t, []string{"transcript", costFile(t, answer("00:40", "a", "1")+undated+answer("00:10", "b", "1"))}, "; cost 30 s, 24 tokens\n", "")
	checkCosts(t, []string{"transcript", t.TempDir()}, "", "is a directory")
	checkCosts(t, []string{"transcript", costFile(t, none+answer("00:40", "b", "1"))}, "; cost 10 s, missing tokens\n", "")
	checkCosts(t, []string{"transcript", costFile(t, answer("00:10", "a", "1")+none)}, "; cost 20 s, 12 tokens\n", "")
	checkCosts(t, []string{"transcript", costFile(t, answer("00:10", "", "1")+answer("00:20", "", "2"))}, "; cost 10 s, 25 tokens\n", "")
	checkCosts(t, []string{"transcript", path, to, from}, "", "is not before")
	checkCosts(t, []string{"transcript", path, from, from}, "", "is not before")
	checkCosts(t, []string{"transcript", path, "x", to}, "", "cannot parse")
	checkCosts(t, []string{"transcript", path, "2026-12-31T11:00:00Z", "2026-12-31T12:00:00Z"}, "", "no answer")
	checkCosts(t, []string{"transcript", path, from}, "", "usage")
	checkCosts(t, []string{"other", path}, "", "usage")
	checkCosts(t, []string{"report", to, from}, "", "is not before")
	checkCosts(t, []string{"transcript", "gone"}, "", "no such file")
	checkCosts(t, nil, "", "usage")
}

func TestCostReport(t *testing.T) {
	type user struct {
		Login string `json:"login"`
	}
	type comment struct {
		Body    string `json:"body"`
		Created string `json:"created_at"`
		User    user   `json:"user"`
	}
	app := func(at string, lines ...string) comment {
		return comment{"Answers.\r\n" + strings.Join(lines, "\n"), at, user{"chidoli-agents[bot]"}}
	}
	const (
		in     = "2026-12-31T10:00:00Z"
		first  = "Tally: tier H, round 1, codex m: "
		second = "Tally: decision review, round 1, codex m: "
	)
	page := func(c ...comment) string {
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	src := gateFixture{"issues/comments?per_page=100&since=2026-12-31T09:59:59Z": page(
		app(in, first+"2 blocking, 1 non-blocking, 1 nit; fixed 4, issue 0, won't fix 0; alone 4; cost 100 s, 1000 tokens",
			"Faults: 5 tried, 4 noticed, 1 not (finding 1); cost 60 s, 90 s of computing; later: 8.7"),
		app(in, first+"1 blocking, 0 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0", "Faults: 3 tried, 3 noticed, 0 not"), // from before
		app("2026-12-31T09:59:59Z", first+"9 blocking, 0 non-blocking, 0 nit; fixed 9, issue 0, won't fix 0; cost 1 s, 1 tokens"),
	) + page(
		app(in, first+"0 blocking, 1 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0; cost 50 s, missing tokens"),
		app(in, second+"0 blocking, 0 non-blocking, 0 nit; fixed 0, issue 0, won't fix 0; cost 7 s, 8 tokens",
			"Tally: tier M, copilot: 0 comments; fixed 0, issue 0, won't fix 0", "Tally: nothing", "Faults: none", "Faults: 2 of 3 noticed", "Faults: 4 tried, 2 noticed (findings 1, 2)",
			"Faults: 12 tried, 11 noticed, 0 not", "Faults: 3 tried, 5 noticed",
			"Faults: 12 tried, 11 noticed,  0 not", "Faults: 12 tried, 11 noticed at once, 0 not", "Faults:  1 tried,  1 noticed,  0 not", " Faults:  4 tried, 4 noticed, 0 not"),
		app("2026-12-31T11:00:00Z", first+"9 blocking, 0 non-blocking, 0 nit; fixed 9, issue 0, won't fix 0; cost 1 s, 1 tokens"),
		comment{first + "9 blocking, 0 non-blocking, 0 nit; fixed 9, issue 0, won't fix 0; cost 1 s, 1 tokens", in, user{"other"}},
	)}
	from, _ := time.Parse(time.RFC3339, in)
	var out strings.Builder
	if err := costReport(src, from, from.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"| Review | Reviewer | Reviews | Blocking | Other | Alone |\n",
		"| Seconds | Reviewer | In all | for each blocking | for each other | for each finding | for each alone |\n",
		"| decision review, round 1 | codex m | 1 | 0 | 0 | missing |\n",
		"| tier H, round 1 | codex m | 3 | 3 | 3 | 4 (1 of 3) |\n",
		"| decision review, round 1 | codex m | 7 | none | none | none | missing |\n",
		"| decision review, round 1 | codex m | 8 | none | none | none | missing |\n",
		"| tier H, round 1 | codex m | 150 (2 of 3) | 75 | 50 | 30 | 25 (1 of 2) |\n",
		"| tier H, round 1 | codex m | 1000 (1 of 3) | 500 | 500 | 250 | 250 |\n",
		"| Series | 4 | 0 |\n| Tried | 13 | 0 |\n| Noticed | 10 | 0 |\n| Not noticed | 3 | 0 |\n",
		"| Cost of the trials by hand | In all | for each tried | for each not noticed |\n| --- | ---: | ---: | ---: |\n| Seconds | 60 (1 of 4) | 12 | 60 |\n| Seconds of computing | 90 (1 of 4) | 18 | 90 |\n",
		"could not be read: 7.\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("want %q in\n%s", want, out.String())
		}
	}
	broken := gateFixture{"issues/comments?per_page=100&since=2026-12-31T09:59:59Z": "[] x"}
	if err := costReport(broken, from, from.Add(time.Hour), &out); err == nil {
		t.Error("the comments are broken, but no error")
	}
	if err := costReport(gateFixture{}, from, from.Add(time.Hour), &out); err == nil {
		t.Error("no comments could be read, but no error")
	}
}

func TestReportOfRuns(t *testing.T) {
	const at = "2026-12-31T10:00:00Z\t"
	path := costFile(t, at+"codex\tm\treview\t20\t0\t200\t7 round 1\n"+at+"codex\tm\treview\t30\t124\tmissing\tmissing\n"+
		at+"codex\tm\treview\t5\t0\t50\n"+at+"agy\tg\twrite\t7\t1\t8\t7 write\n"+at+"agy\th\treview\t9\t1\tmissing\t7 round 1\n"+"\nx\ty\n"+
		"2026-12-31T09:59:59Z\tcodex\tm\treview\t900\t0\t900\t7 round 1\n"+"2026-12-31T11:00:00Z\tcodex\tm\treview\t900\t0\t900\t7 round 1\n")
	from, _ := time.Parse(time.RFC3339, "2026-12-31T10:00:00Z")
	var out strings.Builder
	if err := runReport(path, from, from.Add(time.Hour), &out); err != nil {
		t.Fatal(err)
	}
	const want = "| Runs without tokens |\n| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |\n" +
		"| agy | g | write | 1 | 1 | 0 | 7 | 8 | 0 |\n| agy | h | review | 1 | 1 | 0 | 9 | missing | 1 |\n| codex | m | review | 3 | 1 | 2 | 55 | 250 | 1 |\n"
	if !strings.HasSuffix(out.String(), want) {
		t.Errorf("want %q in\n%s", want, out.String())
	}
	if err := runReport("gone", from, from.Add(time.Hour), &out); err == nil {
		t.Error("no log could be read, but no error")
	}
}

// reportOf is the report on one comment of the App with these lines, in the
// hour in which every run was made.
func reportOf(t *testing.T, lines ...string) string {
	t.Helper()
	got, err := reportBetween(t, 10, 11, map[string]string{"5": at(10), "7": at(10), "8": at(10), "9": at(10)}, said{10, strings.Join(lines, "\n")})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// said is a comment of the App, with the hour of the day at which it was made.
type said struct {
	hour int
	body string
}

func at(hour int) string { return fmt.Sprintf("2026-12-31T%02d:00:00Z", hour) }

// reportBetween is the report from one hour of a day until another. made has
// the dates of the runs; any other is not known to GitHub.
func reportBetween(t *testing.T, from, to int, made map[string]string, comments ...said) (string, error) {
	t.Helper()
	list := []map[string]any{}
	for _, c := range comments {
		list = append(list, map[string]any{"body": c.body, "created_at": at(c.hour), "user": map[string]string{"login": "chidoli-agents[bot]"}})
	}
	data, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	begin, _ := time.Parse(time.RFC3339, at(from))
	end, _ := time.Parse(time.RFC3339, at(to))
	var out strings.Builder
	err = costReport(runFixture{begin.Add(-time.Second).Format(time.RFC3339), string(data), made}, begin, end, &out)
	return out.String(), err
}

type runFixture struct {
	since, comments string
	made            map[string]string
}

func (f runFixture) get(path string, list bool) ([]byte, error) {
	if run, ok := strings.CutPrefix(path, "actions/runs/"); ok && !list {
		switch made := f.made[run]; made {
		case "":
			return nil, errors.New("exit status 1: gh: Not Found (HTTP 404)")
		case "down":
			return nil, errors.New("exit status 1: gh: Bad Gateway (HTTP 502)")
		case "none":
			return []byte(`{"id": 1}`), nil
		default:
			return []byte(`{"created_at": "` + made + `", "run_started_at": "2027-01-09T00:00:00Z"}`), nil
		}
	}
	if path == "issues/comments?per_page=100&since="+f.since && list {
		return []byte(f.comments), nil
	}
	return nil, fmt.Errorf("unexpected question: %s", path)
}

func wantLines(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w+"\n") {
			t.Errorf("want %q in\n%s", w, got)
		}
	}
}

// A fault of the night that no test notices counts as a missing test only if
// it was judged so, and never beside the trials by hand.
func TestReportOfTrials(t *testing.T) {
	const byHand = "Faults: 5 tried, 4 noticed, 1 not (finding 1); cost 60 s, 90 s of computing"
	got := reportOf(t, byHand,
		"Faults of run 7: 9 tried, 5 noticed, 4 not (1 missing test, 2 equivalent, 1 outside the rules, 0 open); cost 2400 s, 4800 s of computing",
		"Faults of run 8: 3 tried, 3 noticed, 0 not (0 missing tests, 0 equivalent, 0 outside the rules, 0 open); cost 600 s, missing s of computing",
		"Faults of run 8: 3 tried, 3 noticed, 1 not (1 missing tests, 0 equivalent, 0 outside the rules, 0 open); cost 600 s, 1 s of computing")
	wantLines(t, got, "| Series | 1 | 2 |", "| Tried | 5 | 12 |", "| Noticed | 4 | 8 |", "| Not noticed | 1 | 4 |",
		"| Missing test | 1 |", "| Equivalent | 2 |", "| Outside the rules | 1 |", "| Open | 0 |", "| Not recorded | 0 |",
		"| Cost of the trials by hand | In all | for each tried | for each not noticed |\n| --- | ---: | ---: | ---: |\n| Seconds | 60 | 12 | 60 |\n| Seconds of computing | 90 | 18 | 90 |",
		"| Cost of the trials at night | In all | for each tried | for each missing test |\n| --- | ---: | ---: | ---: |\n| Seconds | 3000 | 250 | 3000 |\n| Seconds of computing | 4800 (1 of 2) | 533 | 4800 |",
		"Lines that could not be read: 1.")

	// What is open or was never recorded is no missing test, and no 0 either.
	const open = "Faults of run 9: 4 tried, 1 noticed, 3 not (1 missing test, 0 equivalent, 0 outside the rules, 2 open); cost 100 s, 200 s of computing"
	got = reportOf(t, open, "Faults: 8 tried, 6 noticed, 2 not (run 5)")
	wantLines(t, got, "| Series | 0 | 2 |", "| Not noticed | 0 | 5 |", "| Missing test | 1 |", "| Open | 2 |", "| Not recorded | 2 |",
		"| Seconds | missing | missing | missing |", "| Seconds | 100 (1 of 2) | 25 | missing |")

	// The last line on a run counts, and the older form never replaces it.
	got = reportOf(t, "Faults: 4 tried, 1 noticed, 3 not (run 9)", open,
		"Faults of run 9: 4 tried, 1 noticed, 3 not (0 missing tests, 3 equivalent, 0 outside the rules, 0 open); cost 100 s, 200 s of computing",
		"Faults: 4 tried, 1 noticed, 3 not (run 9)")
	wantLines(t, got, "| Series | 0 | 1 |", "| Missing test | 0 |", "| Equivalent | 3 |", "| Open | 0 |", "| Not recorded | 0 |", "| Seconds | 100 | 25 | none |")
	// Nothing was left to judge in an old line with all noticed.
	wantLines(t, reportOf(t, "Faults: 4 tried, 4 noticed, 0 not (run 9); cost 100 s, 200 s of computing"), "| Seconds | 100 | 25 | none |")
}

// The cost for each finding that only one reviewer had, and for each that is
// not blocking: a number that nobody gave is missing, and 0 is none.
func TestReportOfAlone(t *testing.T) {
	line := func(who, found, rest string) string {
		return "Tally: tier H, round 1, codex " + who + ": " + found + " nit; fixed 0, issue 0, won't fix 0" + rest
	}
	got := reportOf(t,
		line("a", "1 blocking, 2 non-blocking, 1", "; alone 2; cost 100 s, 1000 tokens"),
		line("a", "0 blocking, 1 non-blocking, 0", "; alone 0; cost 50 s, 500 tokens"),
		line("a", "0 blocking, 0 non-blocking, 1", "; cost 30 s, 300 tokens"), // the only reviewer
		line("a", "0 blocking, 0 non-blocking, 3", "; alone 3; cost missing s, 200 tokens"),
		line("b", "2 blocking, 0 non-blocking, 0", "; alone 0; cost 10 s, 20 tokens"),
		line("c", "2 blocking, 0 non-blocking, 1", "; cost 10 s, 20 tokens"),
		line("d", "1 blocking, 0 non-blocking, 1", "; alone 1; cost missing s, missing tokens"),
		line("e", "1 blocking, 0 non-blocking, 1", "; alone 3; cost 1 s, 1 tokens"),
		line("e", "1 blocking, 0 non-blocking, 1", "; alone  1; cost 1 s, 1 tokens"))
	wantLines(t, got, "| tier H, round 1 | codex a | 4 | 1 | 8 | 5 (3 of 4) |", "| tier H, round 1 | codex b | 1 | 2 | 0 | 0 |",
		"| tier H, round 1 | codex c | 1 | 2 | 1 | missing |", "| tier H, round 1 | codex d | 1 | 1 | 1 | 1 |",
		"| tier H, round 1 | codex a | 180 (3 of 4) | 180 | 36 | 30 | 75 (2 of 3) |", "| tier H, round 1 | codex a | 2000 | 2000 | 250 | 222 | 340 (3 of 4) |",
		"| Seconds | Reviewer | In all | for each blocking | for each other | for each finding | for each alone |\n| --- | --- | ---: | ---: | ---: | ---: | ---: |\n| tier H, round 1 | codex a | 180 (3 of 4) | 180 | 36 | 30 | 75 (2 of 3) |",
		"| tier H, round 1 | codex b | 10 | 5 | none | 5 | none |", "| tier H, round 1 | codex c | 10 | 5 | 10 | 3 | missing |",
		"| tier H, round 1 | codex d | missing | missing | missing | missing | missing |", "Lines that could not be read: 2.")
}

// A run at night is in the sums of one report only: that of the time in which
// it ran, whenever somebody says what followed from its faults.
func TestReportOfRunAcrossPeriods(t *testing.T) {
	const (
		open   = "Faults of run 7: 9 tried, 5 noticed, 4 not (1 missing test, 1 equivalent, 0 outside the rules, 2 open); cost 2400 s, 4800 s of computing"
		closed = "Faults of run 7: 9 tried, 5 noticed, 4 not (2 missing tests, 1 equivalent, 1 outside the rules, 0 open); cost 2400 s, 4800 s of computing"
		other  = "Faults of run 8: 3 tried, 2 noticed, 1 not (1 missing test, 0 equivalent, 0 outside the rules, 0 open); cost 600 s, 900 s of computing"
		byHand = "Faults: 5 tried, 4 noticed, 1 not; cost 60 s, 90 s of computing"
		tally  = "Tally: tier H, round 1, codex m: 1 blocking, 0 non-blocking, 0 nit; fixed 1, issue 0, won't fix 0; cost 10 s, 20 tokens"
		before = "| Run from before this time, in no sum here |"
	)
	made := map[string]string{"7": at(10), "8": at(11)}
	report := func(from, to int, comments ...said) string {
		t.Helper()
		got, err := reportBetween(t, from, to, made, comments...)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	lacks := func(got, text string) {
		t.Helper()
		if strings.Contains(got, text) {
			t.Errorf("unexpected %q in\n%s", text, got)
		}
	}

	// Judged in the next period: the run stays in the first, with what followed.
	// Of what else was written later, the first has nothing.
	all := []said{{10, open}, {11, closed + "\n" + other + "\n" + byHand + "\n" + tally}}
	first := report(10, 11, all...)
	wantLines(t, first, "| Series | 0 | 1 |", "| Tried | 0 | 9 |", "| Missing test | 2 |", "| Outside the rules | 1 |", "| Open | 0 |",
		"| Seconds | 2400 | 267 | 1200 |", "| Seconds of computing | 4800 | 533 | 2400 |", "Lines that could not be read: 0.")
	lacks(first, before)
	lacks(first, "codex m")
	second := report(11, 12, all...)
	wantLines(t, second, "| Series | 1 | 1 |", "| Tried | 5 | 3 |", "| Missing test | 1 |", "| Equivalent | 0 |", "| Seconds | 600 | 200 | 600 |",
		before+" Missing test | Equivalent | Outside the rules | Open |\n| --- | ---: | ---: | ---: | ---: |\n| 7 | 2 | 1 | 1 | 0 |", "The report of the time in which they ran has their cost; print it again, since it changed.")
	lacks(second, "| 8 |")
	// Both periods in one report: each run once.
	both := report(10, 12, all...)
	wantLines(t, both, "| Series | 1 | 2 |", "| Tried | 5 | 12 |", "| Missing test | 3 |", "| Seconds | 3000 | 250 | 1000 |")
	lacks(both, before)
	// The first report as it was before the run was judged.
	wantLines(t, report(10, 11, all[0]), "| Series | 0 | 1 |", "| Open | 2 |", "| Seconds | 2400 | 267 | missing |")

	// The first line on a run may also come after its period, in either form.
	late := report(10, 11, said{11, closed})
	wantLines(t, late, "| Series | 0 | 1 |", "| Seconds | 2400 | 267 | 1200 |")
	old := said{11, "Faults: 9 tried, 5 noticed, 4 not (run 7); cost 2400 s, 4800 s of computing"}
	wantLines(t, report(10, 11, old), "| Series | 0 | 1 |", "| Not recorded | 4 |")
	wantLines(t, report(11, 12, old), "| Series | 0 | 0 |", "| 7 | missing | missing | missing | missing |")
	// Judged after this period too: nothing here, and a wrong line is counted once.
	wrong := strings.Replace(closed, "9 tried", "8 tried", 1)
	later := report(11, 12, all[0], said{12, closed + "\n" + wrong})
	wantLines(t, later, "| Series | 0 | 0 |", "Lines that could not be read: 0.")
	lacks(later, before)
	wantLines(t, report(12, 13, said{12, closed + "\n" + wrong}), "Lines that could not be read: 1.")
	// The time of the comment decides, not its place in the list.
	wantLines(t, report(10, 12, all[1], all[0]), "| Missing test | 3 |", "| Open | 0 |")
	wantLines(t, report(11, 13, said{12, closed}, said{11, open}), "| 7 | 2 | 1 | 1 | 0 |")

	// What was said in this period counts as such, also if more is said later.
	wantLines(t, report(11, 12, said{11, open}, said{12, closed}), "| 7 | 2 | 1 | 1 | 0 |")
	wantLines(t, report(11, 12, said{11, closed}, said{12, old.body}), "| 7 | 2 | 1 | 1 | 0 |")
	// Of two old lines too the later one counts.
	wantLines(t, report(10, 11, said{11, strings.Replace(old.body, "2400", "2500", 1)}, said{10, old.body}), "| Seconds | 2500 | 278 | missing |")

	// A run that GitHub does not know is in no sum, and said. Any other failure
	// ends the report: a cost must not be missing without a word.
	made["8"] = ""
	wantLines(t, report(11, 12, all...), "| Series | 1 | 0 |", "Runs at night that GitHub does not know, in no sum: 8.")
	lacks(report(10, 11, all...), "does not know")
	for _, answer := range []string{"down", "none", "yesterday"} {
		made["8"] = answer
		if _, err := reportBetween(t, 11, 12, made, all...); err == nil || !strings.Contains(err.Error(), "run 8") {
			t.Errorf("date %q: %v", answer, err)
		}
	}
}
