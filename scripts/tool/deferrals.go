package main

import (
	"errors"
	"fmt"
	"io"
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
	"pr edit": {"R repo=", " add-assignee=", " add-label=", " add-project=", " add-reviewer=", " attach=", "B base=", "b body=", "F body-file=",
		"m milestone=", " remove-assignee=", " remove-label=", " remove-milestone", " remove-project=", " remove-reviewer=", "t title="},
	"issue edit": {"R repo=", " add-assignee=", " add-blocked-by=", " add-blocking=", " add-label=", " add-project=", " add-sub-issue=", " attach=",
		"b body=", "F body-file=", "m milestone=", " parent=", " remove-assignee=", " remove-blocked-by=", " remove-blocking=", " remove-label=",
		" remove-milestone", " remove-parent", " remove-project=", " remove-sub-issue=", " remove-type", "t title=", " type="},
}

var offerMutation = regexp.MustCompile(`(?i)\b(?:markPullRequestReadyForReview|addLabelsToLabelable)\b`)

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
	case name == "pr create":
		// A new pull request has no number to check yet.
		for i, a := range args {
			label := strings.TrimPrefix(strings.TrimPrefix(a, "--label="), "-l")
			if (label != a || i > 0 && (args[i-1] == "--label" || args[i-1] == "-l")) && hasOfferLabel(label) {
				return "", nil, fmt.Errorf("gh pr create cannot add %s; add it with gh pr edit <number>", offerLabel)
			}
		}
		return "", nil, nil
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
		case "add-label":
			offers = offers || hasOfferLabel(f.value)
		}
	}
	if !offers {
		return "", nil, nil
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

func hasOfferLabel(list string) bool {
	for _, l := range strings.Split(list, ",") {
		if strings.EqualFold(strings.Trim(l, " \t\""), offerLabel) {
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
	labels := false
	for _, t := range targets {
		labels = labels || strings.HasSuffix(strings.TrimSuffix(t, "/"), "/labels")
	}
	for _, f := range flags {
		switch f.name {
		case "input":
			if labels {
				return errors.New("gh api --input: the labels cannot be checked; give them as fields")
			}
		case "field", "raw-field":
			key, value, _ := strings.Cut(f.value, "=")
			if strings.HasPrefix(key, "labels") && hasOfferLabel(value) || key == "query" && offerMutation.MatchString(value) {
				return fmt.Errorf("gh api cannot add %s or mark a pull request ready; use gh pr edit, gh issue edit or gh pr ready", offerLabel)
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
