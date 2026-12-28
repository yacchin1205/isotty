package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// setDraft makes a pull request a draft or ready for review. GitHub's
// REST API cannot: only its GraphQL API has the two mutations, which name
// the pull request by its node id, read here from the pinned repository.
func (g *github) setDraft(ctx context.Context, client *http.Client, upstream, target string, body []byte) (*http.Response, error) {
	var asked struct {
		Draft *bool `json:"draft"`
	}
	if err := json.Unmarshal(body, &asked); err != nil || asked.Draft == nil {
		return answer(http.StatusBadRequest, map[string]any{"message": `the body is {"draft": true} or {"draft": false}`}), nil
	}
	get, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream+"/pulls/"+target, nil)
	if err != nil {
		return nil, err
	}
	g.Prepare(get, "", false)
	found, err := client.Do(get)
	if err != nil {
		return nil, err
	}
	if found.StatusCode != http.StatusOK {
		return found, nil
	}
	defer found.Body.Close()
	var pull struct {
		NodeID string `json:"node_id"`
	}
	if err := json.NewDecoder(io.LimitReader(found.Body, 4<<20)).Decode(&pull); err != nil || pull.NodeID == "" {
		return nil, fmt.Errorf("the pull request's answer does not name its node id")
	}
	mutation := "markPullRequestReadyForReview"
	if *asked.Draft {
		mutation = "convertPullRequestToDraft"
	}
	query, err := json.Marshal(map[string]any{
		"query":     "mutation($id: ID!) { " + mutation + "(input: {pullRequestId: $id}) { pullRequest { isDraft } } }",
		"variables": map[string]string{"id": pull.NodeID},
	})
	if err != nil {
		return nil, err
	}
	post, err := http.NewRequestWithContext(ctx, http.MethodPost, g.api+"/graphql", bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	post.Header.Set("Content-Type", "application/json")
	g.Prepare(post, "", false)
	changed, err := client.Do(post)
	if err != nil {
		return nil, err
	}
	if changed.StatusCode != http.StatusOK {
		return changed, nil
	}
	defer changed.Body.Close()
	// GraphQL answers 200 also when it refused, with why in errors.
	var result struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(changed.Body, 4<<20)).Decode(&result); err != nil {
		return nil, fmt.Errorf("read GitHub's answer to %s: %w", mutation, err)
	}
	if len(result.Errors) > 0 {
		return answer(http.StatusUnprocessableEntity, map[string]any{"message": result.Errors[0].Message}), nil
	}
	return answer(http.StatusOK, map[string]any{"draft": *asked.Draft}), nil
}

// answer is a JSON answer of the relay's own, in the shape of GitHub's.
func answer(status int, value map[string]any) *http.Response {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}
