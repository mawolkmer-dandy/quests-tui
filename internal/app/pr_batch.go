package app

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// prBatchSize caps how many PRs share one aliased GraphQL query.
const prBatchSize = 25

// ghGraphQLRunner runs one `gh api graphql` call. It returns stdout even when
// the command fails: gh prints the response body (with any per-alias errors)
// and exits non-zero whenever the response carries an "errors" array.
type ghGraphQLRunner func(query, owner, name string) ([]byte, error)

// prGraphQL is the runner sync passes use; tests swap in a fake.
var prGraphQL ghGraphQLRunner = runGHGraphQL

func runGHGraphQL(query, owner, name string) ([]byte, error) {
	return runCmd("gh", "api", "graphql",
		"-f", "query="+query,
		"-F", "owner="+owner,
		"-F", "name="+name,
	)
}

// prBatchFields is everything the UI reads off a PR: the fields `gh pr view`
// used to return, the head commit's check rollup (per-check, so collapseRollup
// keeps its running-over-failure precedence), and the review tallies.
const prBatchFields = `fragment PRF on PullRequest{state isDraft mergedAt title additions deletions baseRefName headRefName headRefOid ` +
	`commits(last:1){nodes{commit{statusCheckRollup{contexts(first:100){nodes{...on CheckRun{status conclusion} ...on StatusContext{state}}}}}}} ` +
	`reviewThreads(first:100){nodes{isResolved}} latestOpinionatedReviews(first:50){nodes{state}} reviewRequests{totalCount}}`

type prBatchNode struct {
	State       string `json:"state"`
	IsDraft     bool   `json:"isDraft"`
	MergedAt    string `json:"mergedAt"`
	Title       string `json:"title"`
	Additions   int    `json:"additions"`
	Deletions   int    `json:"deletions"`
	BaseRefName string `json:"baseRefName"`
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	Commits     struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct {
					Contexts struct {
						Nodes []prRollupEntry `json:"nodes"`
					} `json:"contexts"`
				} `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	ReviewThreads struct {
		Nodes []struct {
			IsResolved bool `json:"isResolved"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
	// latestOpinionatedReviews is GitHub's own dedup — the latest
	// APPROVED/CHANGES_REQUESTED per reviewer (COMMENTED-only reviewers, like
	// Bugbot, are excluded).
	LatestOpinionatedReviews struct {
		Nodes []struct {
			State string `json:"state"`
		} `json:"nodes"`
	} `json:"latestOpinionatedReviews"`
	ReviewRequests struct {
		TotalCount int `json:"totalCount"`
	} `json:"reviewRequests"`
}

type prBatchResponse struct {
	Data struct {
		Repository map[string]*prBatchNode `json:"repository"`
	} `json:"data"`
	Errors []struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"errors"`
	Message string `json:"message"` // REST-style error body (e.g. a 403 secondary limit)
}

// prChunk is up to prBatchSize PRs of one repo, fetched in one query.
type prChunk struct {
	owner, name string
	codes       []string // "#123", in query order
}

// fetchPRStatuses fetches every target with one aliased GraphQL query per repo
// (chunked at prBatchSize), run one after another — never concurrently, so a
// pass can't trip GitHub's burst limit. A PR that fails to resolve (deleted, no
// access) is left out without affecting its siblings. On a rate-limit response
// the pass stops; rateLimited tells the caller to back off.
func fetchPRStatuses(targets []syncTarget, run ghGraphQLRunner) (statuses []PRStatus, rateLimited bool) {
	for _, chunk := range chunkPRTargets(targets) {
		out, err := run(buildPRBatchQuery(chunk.codes), chunk.owner, chunk.name)
		got, limited := parsePRBatch(out, err, chunk.codes)
		statuses = append(statuses, got...)
		if limited {
			return statuses, true
		}
	}
	return statuses, false
}

// chunkPRTargets groups targets by repo (first-seen repo order) and splits each
// repo's PRs into chunks of at most prBatchSize. Targets with an unparseable
// repo or PR number are dropped.
func chunkPRTargets(targets []syncTarget) []prChunk {
	var repos []string
	byRepo := map[string][]string{}
	for _, t := range targets {
		if _, _, ok := splitRepo(t.prRepo); !ok {
			continue
		}
		if _, ok := prNumber(t.prCode); !ok {
			continue
		}
		if _, seen := byRepo[t.prRepo]; !seen {
			repos = append(repos, t.prRepo)
		}
		byRepo[t.prRepo] = append(byRepo[t.prRepo], t.prCode)
	}
	var chunks []prChunk
	for _, repo := range repos {
		owner, name, _ := splitRepo(repo)
		codes := byRepo[repo]
		for start := 0; start < len(codes); start += prBatchSize {
			end := min(start+prBatchSize, len(codes))
			chunks = append(chunks, prChunk{owner: owner, name: name, codes: codes[start:end]})
		}
	}
	return chunks
}

// prNumber parses "#123" into 123.
func prNumber(code string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(code, "#"))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// prAlias is the GraphQL alias a PR's result comes back under.
func prAlias(code string) string {
	n, _ := prNumber(code)
	return "p" + strconv.Itoa(n)
}

// buildPRBatchQuery builds one repository query with an aliased pullRequest
// field per code: `p123:pullRequest(number:123){...PRF}`.
func buildPRBatchQuery(codes []string) string {
	var b strings.Builder
	b.WriteString(`query($owner:String!,$name:String!){repository(owner:$owner,name:$name){`)
	for _, code := range codes {
		n, _ := prNumber(code)
		b.WriteString(prAlias(code) + ":pullRequest(number:" + strconv.Itoa(n) + "){...PRF} ")
	}
	b.WriteString("}}")
	b.WriteString(prBatchFields)
	return b.String()
}

// parsePRBatch maps one batch response back to PRStatus values, one per alias
// that resolved. A non-nil runErr with a parseable body is normal (gh exits 1
// on partial errors), so the body is read first; rateLimited reports a primary
// or secondary GitHub rate limit in the body or on stderr.
func parsePRBatch(out []byte, runErr error, codes []string) (statuses []PRStatus, rateLimited bool) {
	var resp prBatchResponse
	parsed := len(out) > 0 && json.Unmarshal(out, &resp) == nil
	if isRateLimited(resp, runErr) {
		return nil, true
	}
	if !parsed {
		return nil, false
	}
	for _, code := range codes {
		node := resp.Data.Repository[prAlias(code)]
		if node == nil {
			continue
		}
		statuses = append(statuses, prStatusFromNode(code, node))
	}
	return statuses, false
}

func isRateLimited(resp prBatchResponse, runErr error) bool {
	for _, e := range resp.Errors {
		if e.Type == "RATE_LIMITED" || mentionsRateLimit(e.Message) {
			return true
		}
	}
	if mentionsRateLimit(resp.Message) {
		return true
	}
	if runErr == nil {
		return false
	}
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) && mentionsRateLimit(string(exitErr.Stderr)) {
		return true
	}
	return mentionsRateLimit(runErr.Error())
}

func mentionsRateLimit(s string) bool {
	return strings.Contains(strings.ToLower(s), "rate limit")
}

// prStatusFromNode converts one aliased pullRequest result into the cached
// status, with the same rules the per-PR fetch used: merged/closed outrank CI;
// otherwise the rollup collapses to running/error/success.
func prStatusFromNode(code string, n *prBatchNode) PRStatus {
	st := PRStatus{
		Code:           code,
		Status:         prCIStatus(n),
		CommentsTotal:  len(n.ReviewThreads.Nodes),
		ReviewersTotal: n.ReviewRequests.TotalCount,
		BaseRef:        n.BaseRefName,
		HeadRef:        n.HeadRefName,
		HeadSHA:        n.HeadRefOid,
		Title:          n.Title,
		Additions:      n.Additions,
		Deletions:      n.Deletions,
		Draft:          n.IsDraft,
	}
	for _, t := range n.ReviewThreads.Nodes {
		if t.IsResolved {
			st.CommentsResolved++
		}
	}
	for _, r := range n.LatestOpinionatedReviews.Nodes {
		switch r.State {
		case "APPROVED":
			st.Approvals++
			st.ReviewersTotal++
		case "CHANGES_REQUESTED":
			st.ReviewersTotal++
		}
	}
	if n.MergedAt != "" {
		if t, err := time.Parse(time.RFC3339, n.MergedAt); err == nil {
			st.MergedAt = t
		}
	}
	return st
}

func prCIStatus(n *prBatchNode) string {
	switch strings.ToUpper(n.State) {
	case "MERGED":
		return "merged"
	case "CLOSED":
		return "closed"
	}
	var entries []prRollupEntry
	for _, c := range n.Commits.Nodes {
		if r := c.Commit.StatusCheckRollup; r != nil {
			entries = append(entries, r.Contexts.Nodes...)
		}
	}
	return collapseRollup(entries)
}
