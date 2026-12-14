package redmine

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"unicode/utf8"

	"github.com/yazawa/isotty/internal/isotty/host/redact"
)

// personKeys are the JSON keys under which Redmine puts a person as
// {id, name} in the answers the relay serves, and otherKeys those under
// which an {id, name} is not a person (the relay's own status lists its
// projects). An {id, name} under any other key fails the answer, so a
// person in a field added by a later Redmine or a plugin is not let
// through as text.
var (
	personKeys = map[string]bool{"author": true, "assigned_to": true, "user": true, "watchers": true, "updated_by": true, "default_assignee": true}
	otherKeys  = map[string]bool{
		"project": true, "projects": true, "parent": true, "tracker": true, "trackers": true,
		"status": true, "allowed_statuses": true, "priority": true, "category": true,
		"issue_categories": true, "fixed_version": true, "default_version": true,
		"custom_fields": true, "issue_custom_fields": true, "time_entry_activities": true,
		"enabled_modules": true,
	}
)

// Mark is one replacement in what the VM receives.
type Mark = redact.Mark

// Filter hides contact details, secrets and names in text with the shared
// text filter, and gives each person a Redmine answer names a pseudonym of
// their user id. See docs/REDMINE.md.
type Filter struct {
	*redact.Filter
	salt []byte
}

func NewFilter(salt []byte, gitleaksConfig string) (*Filter, error) {
	text, err := redact.NewFilter(gitleaksConfig)
	if err != nil {
		return nil, err
	}
	return &Filter{Filter: text, salt: salt}, nil
}

// pseudonym is the person with the Redmine user id: six hex digits of a
// keyed hash, the same for the same id under the project's salt.
func (f *Filter) pseudonym(id int) string {
	mac := hmac.New(sha256.New, f.salt)
	mac.Write([]byte(strconv.Itoa(id)))
	return "Person-" + hex.EncodeToString(mac.Sum(nil))[:6]
}

// JSON filters a whole Redmine answer, after hiding the words the human
// listed in their review.
func (f *Filter) JSON(data []byte, hidden []string) ([]byte, []Mark, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, nil, fmt.Errorf("the Redmine answered something that is not JSON: %w", err)
	}
	var marks []Mark
	filtered, err := f.walk(value, "", "", hidden, &marks)
	if err != nil {
		return nil, nil, err
	}
	out, err := json.Marshal(filtered)
	if err != nil {
		return nil, nil, err
	}
	return out, marks, nil
}

// walk filters the value at path; key is the JSON key it sits under, which
// says whether an object is a person.
func (f *Filter) walk(value any, key, path string, hidden []string, marks *[]Mark) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		_, hasID := v["id"]
		_, hasName := v["name"]
		if hasID && hasName && !personKeys[key] && !otherKeys[key] {
			return nil, fmt.Errorf("%s holds an {id, name} the filter does not know as a person or not; the answer is withheld until the filter knows it", path)
		}
		if _, named := v["name"].(string); personKeys[key] && named {
			id, ok := v["id"].(float64)
			if !ok || id != float64(int(id)) || id <= 0 {
				return nil, fmt.Errorf("%s names a person without a user id", path)
			}
			alias := f.pseudonym(int(id))
			v["name"] = alias
			delete(v, "id")
			*marks = append(*marks, Mark{Field: path + ".name", Start: 0, End: utf8.RuneCountInString(alias), Kind: "person"})
			return v, nil
		}
		if v["property"] == "attr" && userAttributes[v["name"]] {
			for _, k := range []string{"old_value", "new_value"} {
				if err := f.pseudonymValue(v, k, path+"."+k, marks); err != nil {
					return nil, err
				}
			}
			return v, nil
		}
		for k, child := range v {
			childPath := k
			if path != "" {
				childPath = path + "." + k
			}
			filtered, err := f.walk(child, k, childPath, hidden, marks)
			if err != nil {
				return nil, err
			}
			v[k] = filtered
		}
		return v, nil
	case []any:
		for i, child := range v {
			filtered, err := f.walk(child, key, fmt.Sprintf("%s[%d]", path, i), hidden, marks)
			if err != nil {
				return nil, err
			}
			v[i] = filtered
		}
		return v, nil
	case string:
		text, found := f.TextHiding(v, hidden)
		for _, m := range found {
			m.Field = path
			*marks = append(*marks, m)
		}
		return text, nil
	default:
		return value, nil
	}
}

// userAttributes are the issue attributes a journal detail records as a
// user id, before and after the change.
var userAttributes = map[any]bool{"assigned_to_id": true, "author_id": true}

// pseudonymValue puts the pseudonym of the user id at key in place of the
// id; a change from or to nobody leaves the value empty or absent.
func (f *Filter) pseudonymValue(detail map[string]any, key, path string, marks *[]Mark) error {
	raw, present := detail[key]
	if !present || raw == nil || raw == "" {
		return nil
	}
	text, ok := raw.(string)
	id, err := strconv.Atoi(text)
	if !ok || err != nil || id <= 0 {
		return fmt.Errorf("%s is not a user id", path)
	}
	alias := f.pseudonym(id)
	detail[key] = alias
	*marks = append(*marks, Mark{Field: path, Start: 0, End: utf8.RuneCountInString(alias), Kind: "person"})
	return nil
}
