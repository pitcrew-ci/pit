// SPDX-License-Identifier: Apache-2.0

package undercut

import (
	"encoding/json"
	"os"

	"github.com/pitcrew-ci/pit/internal/ci"
)

// isFork reports whether the event is a pull request from another repository.
// When the event file cannot be read, it reports true (the safe answer).
func isFork(c ci.Context) bool {
	if c.EventName != "pull_request" && c.EventName != "pull_request_target" {
		return false
	}
	data, err := os.ReadFile(c.EventPath)
	if err != nil {
		return true
	}
	var ev struct {
		PullRequest struct {
			Head struct {
				Repo struct {
					FullName string `json:"full_name"`
				} `json:"repo"`
			} `json:"head"`
		} `json:"pull_request"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(data, &ev); err != nil {
		return true
	}
	head := ev.PullRequest.Head.Repo.FullName
	base := ev.Repository.FullName
	if base == "" {
		base = c.Repository
	}
	return head == "" || head != base
}
