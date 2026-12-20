// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

//go:build go1.18

package schema

import (
	"regexp"
	"strings"
	"testing"
)

// expectedValidationCategories returns the independent expected validation
// error categories for one variable definition and value. It models the
// documented rule contract: required empty/absent values, number digits, bool
// "true"/"false", regex pattern compile/match, and enum membership. Defaults are
// out of scope for this target and remain covered by the existing unit tests.
//
//nolint:cyclop // Independent rule model covers required/type/pattern/enum checks.
func expectedValidationCategories(def VariableDef, val string) []string {
	if val == "" {
		if def.Required {
			return []string{"required"}
		}
		return nil
	}

	switch def.Type {
	case TypeNumber:
		digits := true
		for _, c := range val {
			if c < '0' || c > '9' {
				digits = false
				break
			}
		}
		if !digits {
			return []string{"number"}
		}
	case TypeBool:
		if val != "true" && val != "false" {
			return []string{"true or false"}
		}
	}

	var categories []string
	if def.Pattern != "" {
		re, err := regexp.Compile(def.Pattern)
		if err != nil || !re.MatchString(val) {
			categories = append(categories, "pattern")
		}
	}
	if len(def.Enum) > 0 {
		found := false
		for _, allowed := range def.Enum {
			if val == allowed {
				found = true
				break
			}
		}
		if !found {
			categories = append(categories, "one of")
		}
	}
	return categories
}

// FuzzSchemaVariableValidation tests schema variable validation against arbitrary inputs.
//
//nolint:cyclop // Fuzzing setup requires multiple type/enum branches
func FuzzSchemaVariableValidation(f *testing.F) {
	f.Add("appName", "string", true, "^[a-z0-9-]+$", "my-app", "app1,app2")
	f.Add("port", "number", true, "^[0-9]+$", "8080", "8080,9090")
	f.Add("enableAuth", "boolean", false, "", "true", "true,false")
	f.Add("filePath", "string", true, "", "../../etc/passwd", "")
	f.Add("maliciousStr", "string", false, "^[A-Z]+$", "invalid_value", "FOO,BAR")
	f.Add("emptyVar", "string", false, "", "", "")
	f.Add("requiredMissing", "string", true, "", "", "")
	f.Add("patternOnly", "string", false, "^[a-z]+$", "BAD", "BAD,ok")
	f.Add("enumOnly", "string", false, "", "bronze", "gold,silver")
	f.Add("typeOnly", "number", false, "", "abc", "")
	f.Add("boolOnly", "boolean", false, "", "yes", "")

	f.Fuzz(func(t *testing.T, varName, varTypeStr string, required bool, pattern, val, enumVal string) {
		if varName == "" {
			return
		}

		var varType VariableType
		switch varTypeStr {
		case "number":
			varType = TypeNumber
		case "boolean":
			varType = TypeBool
		default:
			varType = TypeString
		}

		var enumVals []string
		if enumVal != "" {
			enumVals = strings.Split(enumVal, ",")
		}

		def := VariableDef{
			Type:     varType,
			Required: required,
			Pattern:  pattern,
			Enum:     enumVals,
		}
		s := &Schema{
			Description: "Fuzz Test Schema",
			Variables: map[string]VariableDef{
				varName: def,
			},
		}

		metadata := map[string]string{
			varName: val,
		}

		res := Validate(s, metadata)
		if res == nil {
			t.Fatal("Validate returned nil ValidationResult")
		}

		wantCats := expectedValidationCategories(def, val)
		wantErr := len(wantCats) > 0
		if res.HasErrors() != wantErr {
			t.Fatalf("Validate(%q, %q, def=%+v) HasErrors=%v, want %v (want categories=%v, errors=%v)",
				varName, val, def, res.HasErrors(), wantErr, wantCats, res.Errors)
		}
		if len(res.Errors) != len(wantCats) {
			t.Fatalf("Validate(%q, %q, def=%+v) returned %d errors, want %d (categories=%v, errors=%v)",
				varName, val, def, len(res.Errors), len(wantCats), wantCats, res.Errors)
		}
		for i, category := range wantCats {
			err := res.Errors[i]
			if err.VariableName != varName {
				t.Errorf("error %d VariableName = %q, want %q", i, err.VariableName, varName)
			}
			if !strings.Contains(err.Message, category) {
				t.Errorf("error %d message %q does not identify category %q", i, err.Message, category)
			}
		}

		hasErrors := res.HasErrors()
		errMsg := res.Error()
		if hasErrors && errMsg == "" {
			t.Errorf("HasErrors returned true but Error() message was empty")
		}
		if !hasErrors && errMsg != "" {
			t.Errorf("HasErrors returned false but Error() message was %q", errMsg)
		}
	})
}
