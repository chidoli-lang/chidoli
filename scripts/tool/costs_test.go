package main

import (
	"encoding/json"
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
		"| Review | Reviewer | Reviews | Blocking | Other | Seconds | for each blocking | for each finding | Tokens | for each blocking | for each finding |\n",
		"| Cost of the trials | In all | for each not noticed | for each tried |\n",
		"| decision review, round 1 | codex m | 1 | 0 | 0 | 7 | none | none | 8 | none | none |\n",
		"| tier H, round 1 | codex m | 3 | 3 | 3 | 150 (2 of 3) | 75 | 30 | 1000 (1 of 3) | 500 | 250 |\n",
		"| Series | 4 |\n| Tried | 13 |\n| Noticed | 10 |\n| Not noticed | 3 |\n",
		"| Seconds | 60 (1 of 4) | 60 | 12 |\n| Seconds of computing | 90 (1 of 4) | 90 | 18 |\n",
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
