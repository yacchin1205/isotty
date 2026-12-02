package xcode

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
)

// readPlist reads a property list, binary or XML, as plutil turns it into
// XML. JSON would be shorter to read, but plutil refuses it for a list that
// holds a date or data, as an archive's Info.plist does. Strings come back
// as strings and dictionaries as maps; other values as their text.
func readPlist(ctx context.Context, tools Tools, path string) (map[string]any, error) {
	out, err := tools.Output(ctx, "plutil", "-convert", "xml1", "-o", "-", path)
	if err != nil {
		return nil, err
	}
	decoder := xml.NewDecoder(bytes.NewReader(out))
	// plutil writes UTF-8 and names it so; the decoder wants to be told
	// nothing else is coming.
	decoder.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	for {
		token, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == "dict" {
			value, err := plistDict(decoder)
			if err != nil {
				return nil, fmt.Errorf("read %s: %w", path, err)
			}
			return value, nil
		}
	}
}

func plistDict(decoder *xml.Decoder) (map[string]any, error) {
	dict := map[string]any{}
	key := ""
	for {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.EndElement:
			return dict, nil
		case xml.StartElement:
			if t.Name.Local == "key" {
				var k string
				if err := decoder.DecodeElement(&k, &t); err != nil {
					return nil, err
				}
				key = k
				continue
			}
			value, err := plistValue(decoder, t)
			if err != nil {
				return nil, err
			}
			dict[key] = value
		}
	}
}

func plistValue(decoder *xml.Decoder, start xml.StartElement) (any, error) {
	switch start.Name.Local {
	case "dict":
		return plistDict(decoder)
	case "array":
		var values []any
		for {
			token, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			switch t := token.(type) {
			case xml.EndElement:
				return values, nil
			case xml.StartElement:
				value, err := plistValue(decoder, t)
				if err != nil {
					return nil, err
				}
				values = append(values, value)
			}
		}
	case "true", "false":
		return start.Name.Local, decoder.Skip()
	default:
		var text string
		if err := decoder.DecodeElement(&text, &start); err != nil {
			return nil, err
		}
		return text, nil
	}
}

// plistString is the string at a path of keys, "" when there is none.
func plistString(plist map[string]any, keys ...string) (string, error) {
	var value any = plist
	for _, k := range keys {
		dict, ok := value.(map[string]any)
		if !ok {
			return "", errors.New("not a dictionary above " + k)
		}
		value = dict[k]
	}
	if value == nil {
		return "", nil
	}
	s, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%v is not a string", keys)
	}
	return s, nil
}
