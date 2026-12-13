package redmine

import (
	"sigs.k8s.io/yaml"
)

// display lays an answer out for the human's review, and for the host's
// reviewers: the whole of what the VM receives, as YAML. It is not laid
// out as isotty-redmine prints it, since that shows some of the fields
// and the VM gets them all: what is reviewed must be what is delivered.
func display(filtered []byte) (string, error) {
	out, err := yaml.JSONToYAML(filtered)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
