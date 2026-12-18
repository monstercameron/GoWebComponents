package servercomponents

import (
	"maps"

	"github.com/monstercameron/GoWebComponents/v8/internal/jsoncodec"
	"github.com/monstercameron/GoWebComponents/v8/ui"
)

// Descriptor is the serializable server-component model shared with build tools.
type Descriptor struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Props       map[string]string `json:"props,omitempty"`
	ClientSlots []ClientReference `json:"clientSlots,omitempty"`
}

// ClientReference identifies a client-side island passed through a server-only tree.
type ClientReference struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Props  map[string]string `json:"props,omitempty"`
	Export string            `json:"export,omitempty"`
}

// Props configures one server-only component boundary.
type Props struct {
	ID          string
	Name        string
	Props       map[string]string
	ClientSlots []ClientReference
	Render      func() ui.Node
	Placeholder ui.Node
}

// Manifest is emitted by server rendering so bundlers can omit server-only code from the wasm entry.
type Manifest struct {
	Components []Descriptor `json:"components"`
}

// Collect appends a server-only descriptor to a manifest.
func Collect(parseManifest *Manifest, parseProps Props) {
	if parseManifest == nil {
		return
	}
	parseManifest.Components = append(parseManifest.Components, Descriptor{
		ID:          parseProps.ID,
		Name:        parseProps.Name,
		Props:       cloneStringMap(parseProps.Props),
		ClientSlots: cloneClientReferences(parseProps.ClientSlots),
	})
}

// MarshalManifest serializes a server-component manifest into deterministic JSON.
func MarshalManifest(manifest Manifest) ([]byte, error) {
	return jsoncodec.MarshalDeterministic(manifest)
}

// UnmarshalManifest decodes a server-component manifest strictly, rejecting unknown fields.
func UnmarshalManifest(data []byte) (Manifest, error) {
	if len(data) == 0 {
		return Manifest{}, nil
	}
	var manifest Manifest
	if err := jsoncodec.UnmarshalStrict(data, &manifest); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func cloneStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	return maps.Clone(values)
}

func cloneClientReferences(parseValues []ClientReference) []ClientReference {
	if len(parseValues) == 0 {
		return nil
	}
	parseCloned := make([]ClientReference, len(parseValues))
	for parseIndex, parseValue := range parseValues {
		parseCloned[parseIndex] = parseValue
		parseCloned[parseIndex].Props = cloneStringMap(parseValue.Props)
	}
	return parseCloned
}
