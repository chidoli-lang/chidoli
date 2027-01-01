package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The exception holds for the one row of #1317 in #1324, and only that.
func TestGateException(t *testing.T) {
	const row = "| #1317 | More tests around lanes, with the two gaps of #1318 | v0.6.0 |"
	if gateException != (gateRow{"chidoli-lang/chidoli", 1324, 1317, "v0.6.0", row}) {
		t.Fatalf("the exception must stay limited to the row of #1317 in #1324: %+v", gateException)
	}
	saved := gateException
	defer func() { gateException = saved }()
	const text = "| #5 | x, with #8 | v1.11.0 |"
	named := gateRow{"a/b", 6, 5, "v1.11.0", text}
	run := func(name string, e gateRow, status int, want string, change func(gateFixture)) {
		t.Run(name, func(t *testing.T) {
			gateException = e
			f := newGateFixture()
			f["pulls/6"] = fixturePull(6, "## Deferred improvements\n"+text)
			if change != nil {
				change(f)
			}
			f.check(t, true, status, want)
		})
	}
	const pass, refused = "ok   #5 deferred to v1.11.0", "FAIL #5 has no verified maintainer decision for "
	run("the row", named, 0, pass, nil)
	for name, e := range map[string]gateRow{
		"another repository":   {"c/d", 6, 5, "v1.11.0", text},
		"another pull request": {"a/b", 7, 5, "v1.11.0", text},
		"another issue":        {"a/b", 6, 8, "v1.11.0", text},
		"another version":      {"a/b", 6, 5, "v2.0.0", text},
		"another second issue": {"a/b", 6, 5, "v1.11.0", "| #5 | x, with #7 | v1.11.0 |"},
		"other words":          {"a/b", 6, 5, "v1.11.0", "| #5 | y, with #8 | v1.11.0 |"},
	} {
		run(name, e, 1, refused, nil)
	}
	for name, rows := range map[string]string{
		"a space more":        text + " ",
		"a third issue":       "| #5 | x, with #8, #7 | v1.11.0 |",
		"the row twice":       text + "\n" + text,
		"a second row":        text + "\n| #5 | x | v1.11.0 |",
		"two versions in row": "| #5 | x, with #8 | v1.11.0, v2.0.0 |",
	} {
		run(name, named, 1, refused, func(f gateFixture) {
			f["pulls/6"] = fixturePull(6, "## Deferred improvements\n"+rows)
		})
	}
	// Every other check of the decision and of its record still holds.
	run("no approval", named, 1, refused, func(f gateFixture) { f[reviewsPath] = "[]" })
	run("approval of another user", named, 1, refused, func(f gateFixture) { f.replace(reviewsPath, `"owner"`, `"other"`) })
	run("edited after the decision", named, 1, "#6 body was edited after the decision", func(f gateFixture) {
		f.replace("graphql/6", `"lastEditedAt":null`, `"lastEditedAt":"2026-01-03T00:00:00Z"`)
	})
	run("edited after the merge", named, 1, "#6 body was edited after the merge", func(f gateFixture) {
		f.replace("graphql/6", `"lastEditedAt":null`, `"lastEditedAt":"2026-01-06T00:00:00Z"`)
	})
	run("record edited", named, 1, "#5 deferral was edited", func(f gateFixture) {
		f.replace(deferredPath, `"updated_at":"2026-01-06`, `"updated_at":"2026-01-07`)
	})
	run("record before the merge", named, 1, "recorded before its decision", func(f gateFixture) {
		f[deferredPath] = strings.ReplaceAll(f[deferredPath], "01-06", "01-04")
	})
	// A repeated deferral, decided by #7 with the excepted row.
	second := gateRow{"a/b", 7, 5, "v2.0.0", "| #5 | x, with #8 | v2.0.0 |"}
	again := func(rows string) func(gateFixture) {
		return func(f gateFixture) {
			f["pulls/6"] = fixturePull(6, "## Deferred improvements\n- #5 v1.11.0")
			f.secondByPR(rows, "07", "", "08", 9)
			f.replace(inventory, `"closed","comments":2,"body"`, `"open","comments":2,"body"`)
		}
	}
	run("repeated deferral", second, 1, refused+"v2.0.0", again(second.text))
	run("repeated deferral with a proper row", second, 0, "#5 deferred to v2.0.0 (open)", again("| #5 | x | v2.0.0 |"))
}

// offerFixture is an open acceptance pull request #6 of v1.10.0 with the
// given rows, and the issues #5 and #9 and the pull request #8.
func offerFixture(rows string) gateFixture {
	one := func(n int, label, extra string) string { return fixtureIssue(n, "v1.10.0", label, "open", 0, extra) }
	return gateFixture{
		milestones: `[{"title":"v1.9.0"},{"title":"v1.11.0"}][{"title":"v1.10.0"},{"title":"v2.0.0"}]`,
		"issues/5": one(5, "", `"state_reason":null`),
		"issues/6": one(6, "acceptance", `"pull_request":{}`),
		"issues/8": one(8, "", `"pull_request":{}`),
		"issues/9": one(9, "", `"state_reason":null`),
		"pulls/6":  fmt.Sprintf(`{"number":6,"state":"open","merged":false,"milestone":{"title":"v1.10.0"},"body":%q}`, "Text\r\n## Deferred improvements\r\n"+rows+"\n## Other\n#999"),
	}
}

func TestDeferralsOffered(t *testing.T) {
	check := func(name string, f gateFixture, n, status int, want string) {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if got := deferrals(f, &out, "a/b", n); got != status || !strings.Contains(out.String(), want) ||
				(status == 1) != strings.Contains(out.String(), "must not be offered") {
				t.Fatalf("status %d, want %d and %q\n%s", got, status, want, out.String())
			}
		})
	}
	for _, tc := range []struct {
		name, rows string
		status     int
		want       string
	}{
		{"rows", "| Issue | To |\n|---|---|\n| #5 | v1.11.0 |\n| #9 | v1.11.0 |", 0, "#6 defers #9 to v1.11.0"},
		{"items", "- #5 for v1.11.0.", 0, "#6 defers #5 to v1.11.0"},
		{"none", "None.", 0, ""},
		{"empty", "", 1, "no Deferred improvements section listing issues or None."},
		{"second issue", "| #5 | with #9 | v1.11.0 |", 1, "names another issue: | #5 | with #9 | v1.11.0 |"},
		{"second bad row", "| #5 | v1.11.0 |\n| #9 | of #5 | v1.11.0 |", 1, "the row of #9 names another issue"},
		{"two rows", "| #5 | v1.11.0 |\n| #5 | v1.11.0 |", 1, "2 rows for #5"},
		{"no version", "| #5 | later |", 1, "not name exactly one version"},
		{"two versions", "| #5 | v1.11.0 or v2.0.0 |", 1, "not name exactly one version"},
		{"part of a version", "| #5 | v1.11.0.1 |", 1, "not name exactly one version"},
		{"version accepted", "| #5 | v1.10.0 |", 1, "names v1.10.0, not v1.11.0"},
		{"version after the next", "| #5 | v2.0.0 |", 1, "names v2.0.0, not v1.11.0"},
		{"unrecognized item", "- see #5 v1.11.0", 1, "unrecognized item"},
		{"row without a number sign", "| Issue | To |\n|---|---|\n| #5 | v1.11.0 |\n| 9 | v1.11.0 |", 1, "names no issue at its start: | 9 | v1.11.0 |"},
		{"such a row beside None.", "None.\n\n| 9 | v1.11.0 |", 1, "names no issue at its start"},
		{"such a row before the rule", "| Issue | To |\n| 9 | v1.11.0 |\n|---|---|\n| #5 | v1.11.0 |", 1, "names no issue at its start"},
		{"a bad row before a second rule", "| Issue | To |\n|---|---|\n| #5 | v1.11.0 |\n| 9 | v1.11.0 |\n|---|---|", 1, "names no issue at its start: | 9 | v1.11.0 |"},
		{"a second rule", "| Issue | To |\n|---|---|\n|---|---|\n| #5 | v1.11.0 |", 1, "names no issue at its start"},
		{"a rule without a head", "|---|---|\n| #5 | v1.11.0 |", 1, "names no issue at its start"},
		{"indented row", "| #5 | v1.11.0 |\n  | 9 | v1.11.0 |", 1, "names no issue at its start"},
		{"row without a bar at its start", "| Issue | To |\n|---|---|\n| #5 | v1.11.0 |\n9 | v1.11.0 |", 1, "names no issue at its start: 9 | v1.11.0"},
		{"table without bars at its ends", "Issue | To\n--- | :---:\n#5 | v1.11.0\n#9 | v1.11.0\n\nNothing else.", 0, "#6 defers #9 to v1.11.0"},
		{"such a table with a bad row", "Issue | To\n---|---\n#5 | v1.11.0\n9 | v1.11.0", 1, "names no issue at its start"},
		{"a row for a head", "| #5 | v1.11.0 |\n|---|---|\n| #9 | v1.11.0 |", 1, "names no issue at its start: |---|---|"},
		{"item without a number sign", "- #5 v1.11.0\n- 9 v1.11.0", 1, "names no issue at its start: - 9 v1.11.0"},
		{"numbered with a bracket", "- #5 v1.11.0\n1) #9 v1.11.0", 1, "names no issue at its start: 1) #9 v1.11.0"},
		{"such an item without a number sign", "- #5 v1.11.0\n12) 9 v1.11.0", 1, "names no issue at its start: 12) 9 v1.11.0"},
		{"such an item in a table's place", "| Issue | To |\n|---|---|\n| #5 | v1.11.0 |\n\n  1) #9 v1.11.0", 1, "names no issue at its start:   1) #9 v1.11.0"},
		{"only such items", "1) #5 v1.11.0\n2) #9 v1.11.0", 1, "no Deferred improvements section listing issues"},
		{"such an item beside None.", "None.\n\n1) #9 v1.11.0", 1, "names no issue at its start"},
		{"numbered with a dot", "- #5 v1.11.0\n1. 9 v1.11.0", 1, "names no issue at its start: 1. 9 v1.11.0"},
		{"an issue without a mark", "- #5 v1.11.0\n\n#9 v1.11.0", 1, "names no issue at its start: #9 v1.11.0"},
		{"a quoted item", "- #5 v1.11.0\n\n> 1) #9 v1.11.0", 1, "names no issue at its start: > 1) #9 v1.11.0"},
		{"prose with a number", "- #5 v1.11.0\n\n2 of them (see 3) are left out.", 0, "#6 defers #5 to v1.11.0"},
		{"None. and a row", "None.\n- #5 v1.11.0", 1, "says None. and lists deferrals"},
		{"prose beside the rows", "These wait.\n\n- #5 v1.11.0\n\nNothing else does.", 0, "#6 defers #5"},
		{"pull request", "- #8 v1.11.0", 1, "#8 is a pull request"},
		{"missing issue", "- #7 v1.11.0", 1, "cannot read issues/7"},
	} {
		check(tc.name, offerFixture(tc.rows), 6, tc.status, tc.want)
	}
	change := func(rows, path, old, new string) gateFixture {
		f := offerFixture(rows)
		f.replace(path, old, new)
		return f
	}
	const good = "- #5 v1.11.0"
	check("no section", change(good, "pulls/6", "## Deferred", "### Deferred"), 6, 1, "no Deferred improvements section")
	check("two sections", change(good, "pulls/6", "## Other", "## Deferred improvements"), 6, 1, "duplicate")
	check("milestone of no version", change(good, "pulls/6", `{"title":"v1.10.0"}`, `{"title":"later"}`), 6, 1, "no milestone of one")
	check("invalid state", change(good, "issues/6", `"state":"open"`, `"state":"other"`), 6, 1, "invalid data")
	check("no labels", change(good, "issues/6", `"labels":[{"name":"acceptance"}]`, `"labels":null`), 6, 1, "invalid data")
	check("a closed issue", change(good, "issues/5", `"state":"open"`, `"state":"closed"`), 6, 0, "#6 defers #5")
	last := offerFixture("")
	last["pulls/6"] = `{"number":6,"state":"open","merged":false,"milestone":{"title":"v1.10.0"},"body":"## Deferred improvements\n- #5 v1.11.0\n\nEnd."}`
	check("nothing around the list", last, 6, 0, "#6 defers #5")
	check("nothing deferred and no next milestone", change("None.", milestones, `[{"title":"v1.9.0"},{"title":"v1.11.0"}][{"title":"v1.10.0"},{"title":"v2.0.0"}]`, `[{"title":"v1.9.0"},{"title":"v1.10.0"}]`), 6, 0, "")
	check("no milestone", change(good, "pulls/6", `{"title":"v1.10.0"}`, "null"), 6, 1, "no milestone of one")
	check("no next milestone", change(good, milestones, `[{"title":"v1.9.0"},{"title":"v1.11.0"}][{"title":"v1.10.0"},{"title":"v2.0.0"}]`, `[{"title":"v1.9.0"},{"title":"v1.10.0"}]`), 6, 1, "no milestone after v1.10.0")
	check("ambiguous next milestone", change(good, milestones, "v2.0.0", "v1.011.0"), 6, 1, "ambiguous milestone after v1.10.0")
	check("unreadable milestones", change(good, milestones, `"title":"v2.0.0"`, `"title":1`), 6, 1, "invalid page")
	check("unreadable pull request", change(good, "pulls/6", `"merged":false`, `"merged":null`), 6, 1, "inconsistent")
	check("another number", change(good, "issues/6", `"number":6`, `"number":7`), 6, 1, "invalid data")
	check("an issue", offerFixture(good), 5, 0, "#5 is an issue")
	check("a missing item", offerFixture(good), 7, 1, "cannot read issues/7")

	// Without the label, a section is checked all the same, for any version.
	other := func(rows string) gateFixture { return change(rows, "issues/6", "acceptance", "other") }
	check("another pull request that defers", other("- #5 v2.0.0"), 6, 0, "#6 defers #5 to v2.0.0")
	check("another pull request with a bad row", other("- #5 and #9 v2.0.0"), 6, 1, "names another issue")
	f := other(good)
	f.replace("pulls/6", "## Deferred", "### Deferred")
	check("another pull request without a section", f, 6, 0, "#6 lists no deferrals")

	// The exceptions of the check of a version do not hold here.
	saved := gateException
	defer func() { gateException = saved }()
	gateException = gateRow{"a/b", 6, 5, "v1.11.0", "| #5 | with #9 | v1.11.0 |"}
	check("no exception", offerFixture(gateException.text), 6, 1, "names another issue")
}

func TestOffered(t *testing.T) {
	for _, tc := range []struct {
		args string // separated by |
		want string // the repository and items, or part of the error
	}{
		{"pr|ready|7", " [7]"}, {"pr|ready|7|-R|c/d", "c/d [7]"}, {"pr|ready|7|--undo", " []"},
		{"pr|ready", "by its number"}, {"pr|ready|a-branch", "by its number"}, {"pr|ready|07", "by its number"},
		{"pr|ready|https://github.com/a/b/pull/7", "by its number"}, {"pr|ready|7|--new", "not a listed flag"},
		{"pr|ready|7|-R|https://x/c/d", "owner/name"},
		{"pr|edit|7|--add-label|ready-for-human", " [7]"}, {"pr|edit|--add-label=a, Ready-For-Human|7|8", " [7 8]"},
		{"issue|edit|7|--add-label|needs-human,ready-for-human", " [7]"},
		{"pr|edit|--add-label|ready-for-human", "by its number"}, {"pr|edit|7|--new|--add-label|ready-for-human", "not a listed flag"},
		{"pr|edit|7|--remove-label|ready-for-human", " []"}, {"pr|edit|7|--add-label|needs-human", " []"},
		{"pr|edit|7|--body|ready-for-human", " []"}, {"pr|edit|7|--body|ready-for-human|--add-label|x", " []"},
		{"pr|create|--label|needs-human", " []"}, {"pr|create|--label|x,ready-for-human", "cannot add"},
		{"pr|create|--label=ready-for-human", "cannot add"}, {"pr|create|-lready-for-human", "cannot add"},
		{"pr|create|-l|ready-for-human", "cannot add"}, {"pr|create|--draft|-l=ready-for-human|--title|x", "cannot add"},
		{"pr|create|-dlready-for-human", "cannot add"}, {"pr|create|-l|ready-for-human|-l|x", "cannot add"},
		{"pr|create|--new|--label|ready-for-human", "not a listed flag"},
		// What the check reads must not change in the command it is for.
		{"pr|edit|7|--body-file|x|--add-label|ready-for-human", "command of its own, after --body-file"},
		{"pr|edit|7|-bx|--add-label|ready-for-human", "after --body"}, {"pr|edit|7|-m|v1|--add-label|ready-for-human", "after --milestone"},
		{"pr|edit|7|--title|x|--add-label|ready-for-human", " [7]"},
		{"pr|edit|7|--remove-milestone|--add-label|ready-for-human", "after --remove-milestone"},
		{"pr|edit|7|--add-label|ready-for-human,acceptance", "command of its own"},
		{"pr|edit|7|--add-label|ready-for-human|--remove-label|acceptance", "after --remove-label"},
		{"pr|edit|7|--add-label|ready-for-human|--add-label|x|--remove-label|y|--add-project|z", " [7]"}, {"pr|create|--body|ready-for-human", " []"},
		{"issue|create|--label|ready-for-human", " []"}, {"pr|comment|7|--body|ready-for-human", " []"},
		{"api|repos/a/b/issues/7/labels|-f|labels[]=ready-for-human", "cannot add"},
		{"api|-X|PATCH|repos/a/b/issues/7|-F|labels[]=ready-for-human", "cannot add"},
		{"api|repos/a/b/issues/7/labels|--input|x", "labels cannot be checked"},
		{"api|-X|PATCH|repos/a/b/issues/7|--input|x", "labels cannot be checked"},
		{"api|-X|PATCH|repos/a/b/%69ssues/7?x=y|--input|x", "labels cannot be checked"},
		{"api|-X|PATCH|repos/a/b/pulls/7|--input|x", " []"}, {"api|-X|GET|repos/a/b/issues/7|--input|x", " []"},
		{"api|repos/a/b/issues/7/labels?x=y|--input|x", "labels cannot be checked"}, {"api|user|--new", "not a listed flag"},
		{"api|-X|GET|-X|PATCH|repos/a/b/issues/7|--input|x", "labels cannot be checked"}, {"api|-X|PATCH|-X|GET|repos/a/b/issues/7|--input|x", " []"},
		{"api|graphql|-f|query=mutation{removeLabelsFromLabelable(input:{labelIds:[]}){clientMutationId}}", " []"},
		{"api|graphql|-f|query=mutation{updatePullRequest(input:{title:\"x\"}){clientMutationId}}", " []"},
		{"api|graphql|-f|query=mutation{a:removeLabelsFromLabelable(input:{labelIds:[]}){clientMutationId}\nb:addLabelsToLabelable(input:{labelIds:[]}){clientMutationId}}", "none can be added"},
		{"api|repos/a/b/issues/7/labels|-F|labels[]=@x", "from a file"}, {"api|repos/a/b/issues/7/labels|-f|labels[]=@x", " []"},
		{"api|repos/a/b/issues/7/labels|-f|labels[]=needs-human", " []"},
		{"api|graphql|-F|query=@deferrals.go", "none can be added"}, {"api|graphql|-F|query=@gone", "no such file"},
		{"api|graphql|-f|query=mutation{updatePullRequest(input:{labelIds:[]}){clientMutationId}}", "none can be added"},
		{"api|-X|DELETE|repos/a/b/issues/7/labels/ready-for-human", " []"},
		{"api|repos/a/b/issues/7/comments|-f|body=x, ready-for-human, y", " []"},
		{"api|graphql|-f|query=mutation{markPullRequestReadyForReview(input:{}){clientMutationId}}", "none can be added"},
		{"api|graphql|-f|query=mutation{addLabelsToLabelable(input:{}){clientMutationId}}", "none can be added"},
		{"api|graphql|-f|query=mutation{resolveReviewThread(input:{}){clientMutationId}}", " []"},
		{"pr|merge|7|--auto|--squash", " []"}, {"label|create|ready-for-human", " []"}, {"pr", " []"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			repo, items, err := offered(strings.Split(tc.args, "|"))
			got := fmt.Sprintf("%s %v", repo, items)
			if err != nil {
				if !strings.Contains(err.Error(), tc.want) || strings.HasSuffix(tc.want, "]") {
					t.Fatalf("%v, want %q", err, tc.want)
				}
			} else if got != tc.want {
				t.Fatalf("%q, want %q", got, tc.want)
			}
		})
	}
}

// The commands as they are run, with a stub gh: the statuses, the repository
// asked, and the token that a job of GitHub Actions keeps.
func TestDeferralCommands(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	stub := `#!/bin/sh
echo "$2 ${GH_TOKEN-none}" >> "` + log + `"
case "$2" in
*/issues/6) echo '` + offerFixture("")["issues/6"] + `' ;;
*/issues/5) echo '` + offerFixture("")["issues/5"] + `' ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "secret")
	t.Setenv("CHIDOLI_KEEP_TOKEN", "")
	t.Setenv("CHIDOLI_REPO", "")
	for _, tc := range []struct {
		args      string
		keep      string
		status    int
		firstRead string // of the log
	}{
		{"check-deferrals 5", "", 0, "repos/chidoli-lang/chidoli/issues/5 none"},
		{"check-deferrals 5", "1", 0, "repos/chidoli-lang/chidoli/issues/5 secret"},
		{"check-deferrals 6", "", 1, "repos/chidoli-lang/chidoli/issues/6 none"},
		{"check-deferrals", "", 2, ""}, {"check-deferrals x", "", 2, ""}, {"check-deferrals 05", "", 2, ""}, {"check-deferrals 5 6", "", 2, ""},
		{"may-offer issue edit 5 --add-label ready-for-human", "", 0, "repos/chidoli-lang/chidoli/issues/5 none"},
		{"may-offer pr ready 6", "", 2, "repos/chidoli-lang/chidoli/issues/6 none"},
		{"may-offer pr edit 5 6 --add-label ready-for-human", "", 2, "repos/chidoli-lang/chidoli/issues/5 none"},
		{"may-offer pr edit 6 5 --add-label ready-for-human", "", 2, "repos/chidoli-lang/chidoli/issues/6 none"},
		{"may-offer pr ready 5 -R c/d", "", 0, "repos/c/d/issues/5 none"},
		{"may-offer pr ready", "", 2, ""}, {"may-offer pr merge 6", "", 0, ""},
	} {
		t.Run(tc.args+tc.keep, func(t *testing.T) {
			os.Remove(log)
			t.Setenv("CHIDOLI_KEEP_TOKEN", tc.keep)
			status, _ := run(strings.Fields(tc.args))
			read, _ := os.ReadFile(log)
			first, _, _ := strings.Cut(string(read), "\n")
			if status != tc.status || first != tc.firstRead {
				t.Fatalf("status %d, want %d; read %q, want %q", status, tc.status, first, tc.firstRead)
			}
		})
	}
	wrapper, err := os.ReadFile("../check-deferrals.sh")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"check-deferrals.sh": string(wrapper), "build-tool.sh": "#!/bin/sh\necho \"$0.tool\"\n",
		"build-tool.sh.tool": "#!/bin/sh\n[ \"$*\" = 'check-deferrals 7' ] && exit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(filepath.Join(dir, "check-deferrals.sh"), "7")
	if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatal(err)
	}
}
