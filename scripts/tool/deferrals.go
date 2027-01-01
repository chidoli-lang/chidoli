package main

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// checkDeferrals checks, before the maintainer is asked to approve a pull
// request, that the check of the next version will be able to read the
// deferrals it lists: after the merge its description cannot be repaired
// (#1387). It reads the rows with the code of gate.go, without its exceptions.
func checkDeferrals(args []string) (int, error) {
	if len(args) != 1 || !plainNumber.MatchString(args[0]) {
		return 2, errors.New("usage: check-deferrals <number>")
	}
	n, err := strconv.Atoi(args[0])
	if err != nil {
		return 2, err
	}
	repo := defaultRepo()
	return deferrals(githubRepo(repo), os.Stdout, repo, n), nil
}

func defaultRepo() string {
	if repo := os.Getenv("CHIDOLI_REPO"); repo != "" {
		return repo
	}
	return "chidoli-lang/chidoli"
}

// The label that puts an item before the maintainer.
const offerLabel = "ready-for-human"

var plainNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// The flags of the commands that can offer an item, as in commentFlags.
var offerFlags = map[string][]string{
	"pr ready": {"R repo=", " undo"},
	"pr create": {"a assignee=", " attach=", "B base=", "b body=", "F body-file=", "d draft", " dry-run", "e editor", "f fill", " fill-first", " fill-verbose",
		"H head=", "l label=", "m milestone=", " no-maintainer-edit", "p project=", " recover=", "R repo=", "r reviewer=", "T template=", "t title=", "w web"},
	"pr edit": {"R repo=", " add-assignee=", " add-label=", " add-project=", " add-reviewer=", " attach=", "B base=", "b body=", "F body-file=",
		"m milestone=", " remove-assignee=", " remove-label=", " remove-milestone", " remove-project=", " remove-reviewer=", "t title="},
	"issue edit": {"R repo=", " add-assignee=", " add-blocked-by=", " add-blocking=", " add-label=", " add-project=", " add-sub-issue=", " attach=",
		"b body=", "F body-file=", "m milestone=", " parent=", " remove-assignee=", " remove-blocked-by=", " remove-blocking=", " remove-label=",
		" remove-milestone", " remove-parent", " remove-project=", " remove-sub-issue=", " remove-type", "t title=", " type="},
}

// The flags that may stand beside the label in the command that adds it. The
// others change what the check reads, so they need a command of their own.
var besideOffer = map[string]bool{"repo": true, "title": true, "add-label": true, "remove-label": true, "add-assignee": true, "remove-assignee": true,
	"add-project": true, "remove-project": true, "add-reviewer": true, "remove-reviewer": true}

var offerMutation = regexp.MustCompile(`(?i)\b(?:markPullRequestReadyForReview|addLabelsToLabelable|(?:create|update)(?:Issue|PullRequest)\b[\s\S]*\blabelIds)\b`)

// The endpoints of the GitHub API that set the labels of an item.
var labelEndpoint = regexp.MustCompile(`(?i)(?:^|/)issues/[^/]+(?:/labels)?/*$`)

// mayOffer runs for scripts/as-app.sh before a gh command: one that marks a
// pull request ready, or puts offerLabel on an item, runs only if the
// deferrals of the item pass. It prints what is wrong.
func mayOffer(args []string) (int, error) {
	repo, items, err := offered(args)
	if err != nil {
		return 2, fmt.Errorf("nothing was run: %w", err)
	}
	if repo == "" {
		repo = defaultRepo()
	}
	status := 0
	for _, n := range items {
		var out strings.Builder
		if deferrals(githubRepo(repo), &out, repo, n) != 0 {
			fmt.Fprint(os.Stderr, out.String())
			status = 2
		}
	}
	return status, nil
}

// offered returns the items that a gh command offers to the maintainer, and
// the repository if the command names one. It refuses ways to offer one
// that it cannot read.
func offered(args []string) (string, []int, error) {
	if len(args) == 0 {
		return "", nil, nil
	}
	name := strings.Join(args[:min(2, len(args))], " ")
	switch {
	case args[0] == "api":
		return "", nil, offeredByAPI(args)
	case offerFlags[name] == nil:
		return "", nil, nil
	case name != "pr ready" && !strings.Contains(strings.ToLower(strings.Join(args, " ")), offerLabel):
		return "", nil, nil
	}
	flags, targets, err := parseFlags(offerFlags[name], args[2:])
	if err != nil {
		return "", nil, fmt.Errorf("gh %s: %w", name, err)
	}
	repo, offers := "", name == "pr ready"
	for _, f := range flags {
		switch f.name {
		case "repo":
			repo = f.value
		case "undo":
			offers = false
		case "add-label", "label":
			offers = offers || hasLabel(f.value, offerLabel)
		}
	}
	if !offers {
		return "", nil, nil
	}
	if name == "pr create" { // a new pull request has no number to check yet
		return "", nil, fmt.Errorf("gh pr create cannot add %s; add it with gh pr edit <number>", offerLabel)
	}
	for _, f := range flags {
		if name != "pr ready" && !besideOffer[f.name] || strings.HasSuffix(f.name, "-label") && hasLabel(f.value, "acceptance") {
			return "", nil, fmt.Errorf("gh %s: add %s in a command of its own, after --%s %s", name, offerLabel, f.name, f.value)
		}
	}
	if repo != "" && !gateRepoName.MatchString(repo) {
		return "", nil, fmt.Errorf("gh %s: give the repository as owner/name, not %q", name, repo)
	}
	var items []int
	for _, t := range targets {
		n, err := strconv.Atoi(t)
		if err != nil || !plainNumber.MatchString(t) {
			return "", nil, fmt.Errorf("gh %s: name the item by its number, not %q", name, t)
		}
		items = append(items, n)
	}
	if len(items) == 0 {
		return "", nil, fmt.Errorf("gh %s: name the item by its number", name)
	}
	return repo, items, nil
}

func hasLabel(list, label string) bool {
	for _, l := range strings.Split(list, ",") {
		if strings.EqualFold(strings.Trim(l, " \t\""), label) {
			return true
		}
	}
	return false
}

// offeredByAPI refuses to offer an item with gh api: one way is enough.
func offeredByAPI(args []string) error {
	flags, targets, err := parseFlags(apiFlags, args[1:])
	if err != nil {
		return fmt.Errorf("gh api: %w", err)
	}
	labels, reads := false, false
	for _, t := range targets {
		t, _, _ = strings.Cut(t, "?")
		if plain, err := url.PathUnescape(t); err == nil {
			t = plain
		}
		labels = labels || labelEndpoint.MatchString(t)
	}
	for _, f := range flags {
		if f.name == "method" { // the last one counts
			reads = strings.EqualFold(f.value, "GET")
		}
	}
	for _, f := range flags {
		key, value, _ := strings.Cut(f.value, "=")
		path, isFile := strings.CutPrefix(value, "@")
		isFile = isFile && f.name == "field"
		switch {
		case reads:
		case f.name == "input" && labels:
			return errors.New("gh api --input: the labels cannot be checked; give the values as fields")
		case f.name != "field" && f.name != "raw-field":
		case strings.HasPrefix(key, "labels") && isFile:
			return errors.New("gh api: a label from a file cannot be checked; give it as a field")
		case strings.HasPrefix(key, "labels") && hasLabel(value, offerLabel):
			return fmt.Errorf("gh api cannot add %s; use gh pr edit or gh issue edit", offerLabel)
		case key == "query":
			if isFile { // the copy that gh-args made
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				value = string(data)
			}
			if offerMutation.MatchString(value) {
				return errors.New("gh api graphql: a query names labels by their ids, so none can be added here, nor a pull request marked ready; use gh pr edit, gh issue edit or gh pr ready")
			}
		}
	}
	return nil
}

// deferrals returns 0 if item n is an issue, or a pull request that lists no
// deferrals and accepts no version, or one whose every deferral can be read.
func deferrals(src gateSource, out io.Writer, repo string, n int) int {
	g := gate{src: src, out: out, repo: repo, issues: map[int]gateIssue{}, pulls: map[int]gatePull{}}
	g.offeredRows(n)
	if g.failures != 0 {
		fmt.Fprintf(out, "#%d must not be offered to the maintainer: %d failures in its deferrals\n", n, g.failures)
		return 1
	}
	return 0
}

// item reads one issue or pull request into g.issues.
func (g *gate) item(n int) bool {
	var i gateIssue
	if !g.read(fmt.Sprintf("issues/%d", n), &i) {
		return false
	}
	if i.Number != n || i.State != "open" && i.State != "closed" || i.Labels == nil {
		g.fail("#%d has invalid data", n)
		return false
	}
	g.issues[n] = i
	return true
}

func (g *gate) offeredRows(n int) {
	if !g.item(n) {
		return
	}
	if g.issues[n].Pull == nil {
		g.ok("#%d is an issue", n)
		return
	}
	p := g.pull(n)
	if p.Number != n {
		return // pull has failed.
	}
	accepts := g.issues[n].has("acceptance")
	if !accepts && !strings.Contains("\n"+p.Body, "\n## Deferred improvements") {
		g.ok("#%d lists no deferrals", n)
		return
	}
	before := g.failures
	_, listed := g.section(p)
	if g.failures > before {
		return
	}
	if g.strayRows(p); g.failures > before {
		return
	}
	next := ""
	if accepts {
		if p.Milestone == nil || !gateVersion.MatchString(p.Milestone.Title) {
			g.fail("#%d accepts a version but has no milestone of one", n)
			return
		}
		g.version = p.Milestone.Title
		g.milestones()
		if g.failures > before {
			return
		}
		if next, _ = g.next(g.version); next == "" && len(listed) > 0 {
			g.fail("no milestone after %s to defer to", g.version)
			return
		}
	}
	var ids []int
	for id := range listed {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		g.offeredRow(p.Number, id, listed[id], next)
	}
}

// The line below the head of a table, which needs no bar at its ends.
var tableRule = regexp.MustCompile(`^\s*(?:\|(?:\s*:?-+:?\s*\|)*\s*:?-+:?\s*\|?|:?-+:?\s*(?:\|\s*:?-+:?\s*)*\|(?:\s*:?-+:?)?)\s*$`)

// offeredItem is the start of a line that lists something, also numbered like
// "1)", quoted, or only an issue: wider than itemStart, with which a version is
// checked.
var offeredItem = regexp.MustCompile(`^[ \t>]*(?:[|*+-]|[0-9]+[.)]|#[1-9])`)

// strayRows fails for a row or an item of the section that names no issue in
// the way that the check of a version reads, which would pass over it: its
// deferral would be lost. Only the head of a table and its rule may stand there.
func (g *gate) strayRows(p gatePull) {
	inside, head, table, rows, none := false, false, false, 0, false
	lines := strings.Split(strings.ReplaceAll(p.Body, "\r\n", "\n"), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "## ") {
			inside, table = strings.HasPrefix(line, "## Deferred improvements"), false
			continue
		}
		if !inside {
			continue
		}
		none = none || line == "None."
		switch {
		case head: // this is its rule
			head, table = false, true
		case strings.TrimSpace(line) == "":
			table = false
		case listedIssue.MatchString(line):
			rows++
		case !table && i+1 < len(lines) && tableRule.MatchString(lines[i+1]):
			head = true
		case table || offeredItem.MatchString(line):
			g.fail("#%d: this row of the deferrals names no issue at its start: %s", p.Number, line)
		}
	}
	if none && rows > 0 {
		g.fail("#%d says None. and lists deferrals", p.Number)
	}
}

// offeredRow checks the rows that pull request pr has for issue id. next is
// the version they must name; if it is "", any one version will do.
func (g *gate) offeredRow(pr, id int, rows []string, next string) {
	before := g.failures
	if len(rows) != 1 {
		g.fail("#%d has %d rows for #%d, not one", pr, len(rows), id)
		return
	}
	if !g.namesOnly(pr, id, rows[0]) {
		g.fail("#%d: the row of #%d names another issue: %s", pr, id, rows[0])
	}
	if named := versions(rows[0]); len(named) != 1 || !gateVersion.MatchString(named[0]) {
		g.fail("#%d: the row of #%d does not name exactly one version: %s", pr, id, rows[0])
	} else if next != "" && named[0] != next {
		g.fail("#%d: the row of #%d names %s, not %s", pr, id, named[0], next)
	}
	if g.item(id) && g.issues[id].Pull != nil {
		g.fail("#%d: #%d is a pull request, not an issue", pr, id)
	}
	if g.failures == before {
		g.ok("#%d defers #%d to %s", pr, id, versions(rows[0])[0])
	}
}
