package dok

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A task is created as DOK was seen to take one: with a time limit, its
// tags, the command after the entrypoint, and an environment only when
// there is one, since DOK refuses an environment that is null.
func TestCreateSendsWhatDOKTakes(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, password, ok := r.BasicAuth(); !ok || user != "token" || password != "secret" || r.Method+" "+r.URL.Path != "POST /tasks/" {
			t.Errorf("%s %s as %s", r.Method, r.URL.Path, user)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies = append(bodies, body)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id": "t1", "status": "waiting", "tags": ["a"], "containers": [{"image": "i", "plan": "h100-80gb", "exit_code": null}], "artifact": null}`))
	}))
	defer server.Close()
	client := &Client{base: server.URL, token: "token", secret: "secret", http: server.Client()}
	spec := TaskSpec{Name: "isotty-abc-eval", Tags: []string{"isotty-abc", "isotty-name-eval"}, Image: "i", Plan: "h100-80gb",
		Entrypoint: []string{"sh", "-c", "script", "isotty"}, Command: []string{"true"}, TimeLimit: 10 * time.Minute}
	task, err := client.Create(spec)
	if err != nil || task.ID != "t1" || task.Status != StatusWaiting || task.Containers[0].ExitCode != nil {
		t.Fatalf("task %+v, %v", task, err)
	}
	spec.Environment = map[string]string{"ISOTTY_INPUT_URL": "https://bucket/in"}
	if _, err := client.Create(spec); err != nil {
		t.Fatal(err)
	}
	container := bodies[0]["containers"].([]any)[0].(map[string]any)
	if _, has := container["environment"]; has || bodies[0]["execution_time_limit_sec"] != float64(600) || container["plan"] != "h100-80gb" {
		t.Fatalf("a task without an environment was sent as %v", bodies[0])
	}
	if env := bodies[1]["containers"].([]any)[0].(map[string]any)["environment"].(map[string]any); env["ISOTTY_INPUT_URL"] != "https://bucket/in" {
		t.Fatalf("a task with an environment was sent as %v", bodies[1])
	}
}
