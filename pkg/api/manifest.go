package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"sigs.k8s.io/yaml"
)

// A comment may follow, as in "--- # the database".
var docSeparator = regexp.MustCompile(`(?m)^---(?:[ \t]+#.*)?\s*$`)

// ParseManifest parses a multi-document YAML (or JSON) manifest into
// objects. Unknown fields are rejected to catch typos such as "replica:".
func ParseManifest(data []byte) ([]Object, error) {
	var objs []Object
	for i, doc := range docSeparator.Split(string(data), -1) {
		if strings.TrimSpace(stripComments(doc)) == "" {
			continue
		}
		js, err := yaml.YAMLToJSON([]byte(doc))
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", i+1, err)
		}
		var tm TypeMeta
		if err := json.Unmarshal(js, &tm); err != nil {
			return nil, fmt.Errorf("document %d: %w", i+1, err)
		}
		if tm.Kind == "" {
			return nil, fmt.Errorf("document %d: missing kind", i+1)
		}
		ri, ok := LookupResource(tm.Kind)
		if !ok {
			return nil, fmt.Errorf("document %d: unknown kind %q", i+1, tm.Kind)
		}
		obj := ri.New()
		dec := json.NewDecoder(bytes.NewReader(js))
		dec.DisallowUnknownFields()
		if err := dec.Decode(obj); err != nil {
			return nil, fmt.Errorf("document %d (%s): %w", i+1, tm.Kind, err)
		}
		objs = append(objs, obj)
	}
	return objs, nil
}

func stripComments(doc string) string {
	var b strings.Builder
	for _, line := range strings.Split(doc, "\n") {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "#") {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// manifest is the user-editable view of an object: no status and no
// system-managed metadata.
type manifest struct {
	APIVersion string           `json:"apiVersion"`
	Kind       string           `json:"kind"`
	Metadata   manifestMetadata `json:"metadata"`
	Spec       any              `json:"spec,omitempty"`
	Data       any              `json:"data,omitempty"`
}

type manifestMetadata struct {
	Name        string            `json:"name"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// ManifestYAML renders objects as an editable YAML manifest.
func ManifestYAML(objs ...Object) ([]byte, error) {
	var out bytes.Buffer
	for i, obj := range objs {
		m := obj.GetObjectMeta()
		mf := manifest{
			APIVersion: APIVersion,
			Kind:       obj.GetKind(),
			Metadata:   manifestMetadata{Name: m.Name, Labels: m.Labels, Annotations: m.Annotations},
		}
		switch obj.(type) {
		case *ConfigMap, *Secret:
			mf.Data = SpecOf(obj)
		default:
			mf.Spec = SpecOf(obj)
		}
		b, err := yaml.Marshal(mf)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteString("---\n")
		}
		out.Write(b)
	}
	return out.Bytes(), nil
}
