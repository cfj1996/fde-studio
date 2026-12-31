package bizpack

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

type docHeader struct {
	empty bool
	kind  string
}

func inspectDocuments(data []byte, sourceName string) ([]docHeader, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var headers []docHeader
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", sourceName, err)
		}
		if isEmptyDocument(&doc) {
			headers = append(headers, docHeader{empty: true})
			continue
		}
		if err := validateYAML12Node(&doc, sourceName, false); err != nil {
			return nil, err
		}
		hdr, err := extractHeader(&doc, sourceName)
		if err != nil {
			return nil, err
		}
		headers = append(headers, hdr)
	}
	return headers, nil
}

func isEmptyDocument(doc *yaml.Node) bool {
	if doc == nil || doc.Kind == 0 {
		return true
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return true
		}
		c := doc.Content[0]
		return c.Kind == yaml.ScalarNode && c.Tag == "!!null" && c.Value == "" && c.Anchor == "" && c.Style == 0
	}
	return false
}

func validateYAML12Node(n *yaml.Node, sourceName string, isMapKey bool) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("%s:%d:%d: YAML aliases (*%s) are forbidden", sourceName, n.Line, n.Column, n.Value)
	}
	if n.Anchor != "" {
		return fmt.Errorf("%s:%d:%d: YAML anchors (&%s) are forbidden", sourceName, n.Line, n.Column, n.Anchor)
	}
	if n.Tag == "!!merge" {
		return fmt.Errorf("%s:%d:%d: YAML 1.1 merge tag (!!merge) is forbidden", sourceName, n.Line, n.Column)
	}

	const quotedMask = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle
	const explicitStrMask = quotedMask | yaml.LiteralStyle | yaml.FoldedStyle
	isQuoted := n.Style&quotedMask != 0

	if n.Tag == "!!bool" && n.Value != "true" && n.Value != "false" {
		return fmt.Errorf("%s:%d:%d: non-YAML-1.2 boolean literal %q is forbidden (use true or false)", sourceName, n.Line, n.Column, n.Value)
	}

	if isMapKey {
		if n.Kind != yaml.ScalarNode {
			return fmt.Errorf("%s:%d:%d: non-scalar YAML mapping key is forbidden", sourceName, n.Line, n.Column)
		}
		if !isQuoted && n.Value == "<<" {
			return fmt.Errorf("%s:%d:%d: YAML 1.1 merge key (<<) is forbidden", sourceName, n.Line, n.Column)
		}
		return nil
	}

	if n.Kind == yaml.ScalarNode && n.Style&explicitStrMask == 0 {
		switch strings.ToLower(strings.TrimSpace(n.Value)) {
		case "on", "off", "yes", "no":
			return fmt.Errorf("%s:%d:%d: unquoted YAML 1.1 implicit boolean %q is forbidden", sourceName, n.Line, n.Column, n.Value)
		}
	}

	if n.Kind == yaml.MappingNode {
		return validateYAML12Mapping(n, sourceName)
	}

	for _, child := range n.Content {
		if err := validateYAML12Node(child, sourceName, false); err != nil {
			return err
		}
	}
	return nil
}

func validateYAML12Mapping(n *yaml.Node, sourceName string) error {
	const quotedMask = yaml.SingleQuotedStyle | yaml.DoubleQuotedStyle
	seenKeys := make(map[string]struct{}, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if err := validateYAML12Node(k, sourceName, true); err != nil {
			return err
		}
		if k.Tag == "!!merge" || (k.Style&quotedMask == 0 && k.Value == "<<") {
			return fmt.Errorf("%s:%d:%d: YAML 1.1 merge key (<<) is forbidden", sourceName, k.Line, k.Column)
		}
		if _, dup := seenKeys[k.Value]; dup {
			return fmt.Errorf("%s:%d:%d: duplicate YAML key %q", sourceName, k.Line, k.Column, k.Value)
		}
		seenKeys[k.Value] = struct{}{}
		if err := validateYAML12Node(v, sourceName, false); err != nil {
			return err
		}
	}
	return nil
}

func extractHeader(doc *yaml.Node, sourceName string) (docHeader, error) {
	root := doc
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	if root.Kind != yaml.MappingNode {
		return docHeader{}, fmt.Errorf("%s:%d:%d: expected YAML mapping document", sourceName, root.Line, root.Column)
	}
	var apiVersion, kind string
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if k.Kind != yaml.ScalarNode || v.Kind != yaml.ScalarNode {
			continue
		}
		switch k.Value {
		case "apiVersion":
			apiVersion = v.Value
		case "kind":
			kind = v.Value
		}
	}
	if apiVersion != APIVersionV02 {
		return docHeader{}, fmt.Errorf("%s:%d:%d: unsupported apiVersion %q (want %q)", sourceName, root.Line, root.Column, apiVersion, APIVersionV02)
	}
	if !isValidKind(kind) {
		return docHeader{}, fmt.Errorf("%s:%d:%d: unknown kind %q", sourceName, root.Line, root.Column, kind)
	}
	return docHeader{kind: kind}, nil
}

func isValidKind(kind string) bool {
	switch kind {
	case KindPack, KindShared, KindRequest, KindUploadChannel, KindValueSet,
		KindObject, KindMapping, KindOperation, KindUISection, KindUIView, KindEvidence, KindConflict:
		return true
	default:
		return false
	}
}
