package flowlang

import (
	"fmt"
	"regexp"
	"strings"
	"sync"
)

const (
	maxRegexPatternLen = 256
	maxRegexInputBytes = 64 * 1024
	maxRegexCacheSize  = 256
)

var (
	regexCacheMu sync.RWMutex
	regexCache   = make(map[string]*regexp.Regexp)
)

func init() {
	for k, v := range secBuiltinFuncs {
		builtinFuncs[k] = v
	}
}

var secBuiltinFuncs = map[string]BuiltinFunc{
	"matches": {
		Name: "matches", MinArgs: 2, MaxArgs: 2, CostPerCall: 8,
		CheckTypes: checkBinaryStringBool,
		Eval:       evalMatches,
	},
	"mask_id_card": {
		Name: "mask_id_card", MinArgs: 1, MaxArgs: 1, ClearsTaint: true, CostPerCall: 2,
		CheckTypes: checkUnaryStringOrNullable,
		Eval:       evalMaskIDCard,
	},
	"mask_bank_card": {
		Name: "mask_bank_card", MinArgs: 1, MaxArgs: 1, ClearsTaint: true, CostPerCall: 2,
		CheckTypes: checkUnaryStringOrNullable,
		Eval:       evalMaskBankCard,
	},
}

func compileSafeRE2(pattern string) (*regexp.Regexp, error) {
	if len(pattern) > maxRegexPatternLen {
		return nil, fmt.Errorf("matches(): regex pattern length %d exceeds limit %d", len(pattern), maxRegexPatternLen)
	}
	regexCacheMu.RLock()
	re, ok := regexCache[pattern]
	regexCacheMu.RUnlock()
	if ok {
		return re, nil
	}
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("matches(): invalid RE2 pattern: %w", err)
	}
	regexCacheMu.Lock()
	if len(regexCache) >= maxRegexCacheSize {
		regexCache = make(map[string]*regexp.Regexp)
	}
	regexCache[pattern] = compiled
	regexCacheMu.Unlock()
	return compiled, nil
}

func evalMatches(_ *EvalContext, args []Value) (Value, error) {
	if args[0].Kind != ValString || args[1].Kind != ValString {
		return NullValue(), fmt.Errorf("matches(): expects (string, string)")
	}
	if len(args[0].Str) > maxRegexInputBytes {
		return NullValue(), fmt.Errorf("matches(): input length %d exceeds %d-byte safety limit", len(args[0].Str), maxRegexInputBytes)
	}
	re, err := compileSafeRE2(args[1].Str)
	if err != nil {
		return NullValue(), err
	}
	return BoolValue(re.MatchString(args[0].Str)), nil
}

func evalMaskIDCard(_ *EvalContext, args []Value) (Value, error) {
	if args[0].IsNull() {
		return StringValue(""), nil
	}
	if args[0].Kind != ValString {
		return NullValue(), fmt.Errorf("mask_id_card(): expects string, got %s", args[0].Kind)
	}
	s := strings.TrimSpace(args[0].Str)
	runes := []rune(s)
	if len(runes) < 8 {
		return StringValue("***"), nil
	}
	return StringValue(string(runes[:3]) + strings.Repeat("*", len(runes)-7) + string(runes[len(runes)-4:])), nil
}

func evalMaskBankCard(_ *EvalContext, args []Value) (Value, error) {
	if args[0].IsNull() {
		return StringValue(""), nil
	}
	if args[0].Kind != ValString {
		return NullValue(), fmt.Errorf("mask_bank_card(): expects string, got %s", args[0].Kind)
	}
	digits := strings.ReplaceAll(strings.TrimSpace(args[0].Str), " ", "")
	runes := []rune(digits)
	if len(runes) < 8 {
		return StringValue("****"), nil
	}
	return StringValue(string(runes[:4]) + " **** **** " + string(runes[len(runes)-4:])), nil
}
