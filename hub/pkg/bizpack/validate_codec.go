package bizpack

import "fmt"

func validateCodecAndMappingDefs(p *Pack, c *issueCollector) {
	compiledCodecs := make(map[string]compiledCodec)
	for i, s := range p.Shared {
		base := fmt.Sprintf("shared[%s].codecs", elemKey(s.ID, i))
		for _, subKey := range sortedMapKeys(s.Codecs) {
			path := fmt.Sprintf("%s[%s]", base, subKey)
			canon := SharedCanonicalID(s.ID, subKey)
			cc, err := compileCodec(canon, s.Codecs[subKey])
			if err != nil {
				c.add(CodeInvalidCodec, path, err.Error())
				continue
			}
			if _, exists := compiledCodecs[canon]; !exists {
				compiledCodecs[canon] = cc
			}
		}
	}

	shapes := indexObjectFieldShapes(p)
	for i, m := range p.Mappings {
		validateSingleMappingDef(m, elemKey(m.ID, i), shapes[m.Object], compiledCodecs, c)
	}
}

func validateSingleMappingDef(
	m Mapping,
	mapKey string,
	objShapes map[string]fieldShape,
	compiledCodecs map[string]compiledCodec,
	c *issueCollector,
) {
	base := fmt.Sprintf("mappings[%s].fields", mapKey)
	seenWire := make(map[string]string, len(m.Fields))
	for _, dk := range sortedMapKeys(m.Fields) {
		fPath := fmt.Sprintf("%s[%s]", base, dk)
		if dk == "" {
			c.add(CodeInvalidCodec, fPath, "mapping domain field name must not be empty")
		}
		fm := m.Fields[dk]
		if fm.Wire == "" {
			c.add(CodeInvalidCodec, fPath+".wire", "mapping wire field name must not be empty")
		} else if prevDomain, dup := seenWire[fm.Wire]; dup {
			c.addf(CodeInvalidCodec, fPath+".wire",
				"duplicate wire field %q (already mapped by domain field %q)", fm.Wire, prevDomain)
		} else {
			seenWire[fm.Wire] = dk
		}

		var cc compiledCodec
		if fm.Codec != "" {
			found, ok := compiledCodecs[fm.Codec]
			if !ok {
				continue
			}
			cc = found
		}
		if fm.Default != nil {
			shape := fieldShapeDynamic
			if objShapes != nil {
				shape = objShapes[dk]
			}
			if _, err := normalizeFieldDefault(m.ID, dk, fm.Wire, shape, cc, fm.Default); err != nil {
				c.add(CodeInvalidCodec, fPath+".default", err.Error())
			}
		}
	}
}
