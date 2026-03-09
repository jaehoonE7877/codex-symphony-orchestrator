package workflow

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tokenPattern = regexp.MustCompile(`(?s)(\{\{\s*([^}]+?)\s*\}\}|\{%\s*(if\s+(.+?)|else|endif)\s*%\})`)

type frame struct {
	parentEnabled bool
	condition     bool
	elseSeen      bool
}

// RenderStrict renders a minimal strict template surface compatible with the
// workflow contract used in the original repository.
func RenderStrict(tmpl string, context map[string]any) (string, error) {
	var stack []frame
	var out strings.Builder

	lastIndex := 0
	currentEnabled := true

	for _, match := range tokenPattern.FindAllStringSubmatchIndex(tmpl, -1) {
		start, end := match[0], match[1]
		variableStart, variableEnd := match[4], match[5]
		ifExprStart, ifExprEnd := match[8], match[9]

		if currentEnabled && start > lastIndex {
			out.WriteString(tmpl[lastIndex:start])
		}
		lastIndex = end

		if variableStart >= 0 && variableEnd >= 0 {
			if !currentEnabled {
				continue
			}
			path := strings.TrimSpace(tmpl[variableStart:variableEnd])
			value, err := lookupPath(context, path)
			if err != nil {
				return "", err
			}
			out.WriteString(renderValue(value))
			continue
		}

		fullDirective := strings.TrimSpace(tmpl[start:end])
		if strings.HasPrefix(fullDirective, "{% if") {
			condition := false
			if currentEnabled {
				path := strings.TrimSpace(tmpl[ifExprStart:ifExprEnd])
				value, err := lookupPathAllowMissing(context, path)
				if err != nil {
					return "", err
				}
				condition = isTruthy(value)
			}
			stack = append(stack, frame{
				parentEnabled: currentEnabled,
				condition:     condition,
				elseSeen:      false,
			})
			currentEnabled = currentEnabled && condition
			continue
		}

		if fullDirective == "{% else %}" {
			if len(stack) == 0 {
				return "", fmt.Errorf("workflow template parse error: unmatched else")
			}
			top := &stack[len(stack)-1]
			if top.elseSeen {
				return "", fmt.Errorf("workflow template parse error: duplicate else")
			}
			top.elseSeen = true
			currentEnabled = top.parentEnabled && !top.condition
			continue
		}

		if fullDirective == "{% endif %}" {
			if len(stack) == 0 {
				return "", fmt.Errorf("workflow template parse error: unmatched endif")
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			currentEnabled = top.parentEnabled
		}
	}

	if currentEnabled && lastIndex < len(tmpl) {
		out.WriteString(tmpl[lastIndex:])
	}

	if len(stack) > 0 {
		return "", fmt.Errorf("workflow template parse error: unterminated if block")
	}

	return strings.TrimSpace(out.String()), nil
}

func lookupPath(context any, path string) (any, error) {
	value, err := lookupPathAllowMissing(context, path)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, fmt.Errorf("workflow template render error: missing variable %q", path)
	}
	return value, nil
}

func lookupPathAllowMissing(context any, path string) (any, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("workflow template render error: empty variable path")
	}

	current := context
	for _, segment := range strings.Split(path, ".") {
		var ok bool
		current, ok = lookupSegment(current, segment)
		if !ok {
			return nil, nil
		}
	}
	return current, nil
}

func lookupSegment(value any, key string) (any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		child, ok := typed[key]
		return child, ok
	case map[string]string:
		child, ok := typed[key]
		if !ok {
			return nil, false
		}
		return child, true
	case map[string]int:
		child, ok := typed[key]
		if !ok {
			return nil, false
		}
		return child, true
	}

	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return nil, false
	}
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}

	if rv.Kind() != reflect.Struct {
		return nil, false
	}

	rt := rv.Type()
	for index := 0; index < rt.NumField(); index++ {
		field := rt.Field(index)
		if strings.EqualFold(field.Name, key) {
			return rv.Field(index).Interface(), true
		}

		for _, tag := range []string{"json", "yaml"} {
			tagValue := field.Tag.Get(tag)
			if tagValue == "" {
				continue
			}
			tagValue = strings.Split(tagValue, ",")[0]
			if tagValue == key {
				return rv.Field(index).Interface(), true
			}
		}
	}

	return nil, false
}

func isTruthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return strings.TrimSpace(typed) != ""
	case []string:
		return len(typed) > 0
	case []any:
		return len(typed) > 0
	case time.Time:
		return !typed.IsZero()
	}

	rv := reflect.ValueOf(value)
	if !rv.IsValid() {
		return false
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map, reflect.String:
		return rv.Len() > 0
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int() != 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return rv.Uint() != 0
	case reflect.Float32, reflect.Float64:
		return rv.Float() != 0
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return false
		}
		return isTruthy(rv.Elem().Interface())
	default:
		return true
	}
}

func renderValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(typed)
	case int64:
		return strconv.FormatInt(typed, 10)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case time.Time:
		return typed.UTC().Format(time.RFC3339)
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(payload)
}
