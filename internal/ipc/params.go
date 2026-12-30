package ipc

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// Validator 表示支持自定义合法性校验的 IPC 参数类型。
// 当 ParseParams 的目标类型 T（或其指针 *T）实现该接口时，
// 会在 JSON 反序列化与必填字段检查通过后自动调用 Validate。
type Validator interface {
	Validate() error
}

var (
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// ParseParams 解析并校验 IPC 请求的 JSON 参数：
//  1. 拒绝空参数、纯空白或 null；
//  2. 将 JSON 反序列化为目标类型 T；
//  3. 若 T（或嵌套结构体/切片元素）包含带 `ipc:"required"` 标签的字段，校验对应 JSON 字段存在且不为 null；
//  4. 若 T 或 *T 实现了 Validator 接口，调用 Validate 校验业务合法性。
//
// 任意校验失败时均返回错误码为 ErrCodeInvalidParams 的 *RPCError。
func ParseParams[T any](params json.RawMessage) (T, *RPCError) {
	var zero T

	trimmed := bytes.TrimSpace(params)
	if len(trimmed) == 0 || isJSONNull(trimmed) {
		return zero, &RPCError{
			Code:    ErrCodeInvalidParams,
			Message: "params must not be empty",
		}
	}

	var dst T
	if err := json.Unmarshal(trimmed, &dst); err != nil {
		return zero, &RPCError{
			Code:    ErrCodeInvalidParams,
			Message: fmt.Sprintf("invalid params: %v", err),
		}
	}

	if missing := findMissingRequiredFields(trimmed, reflect.TypeFor[T](), ""); len(missing) > 0 {
		return zero, &RPCError{
			Code:    ErrCodeInvalidParams,
			Message: fmt.Sprintf("missing required params: %s", strings.Join(missing, ", ")),
		}
	}

	if err := validateParsedParams(&dst); err != nil {
		return zero, &RPCError{
			Code:    ErrCodeInvalidParams,
			Message: err.Error(),
		}
	}

	return dst, nil
}

func validateParsedParams[T any](dst *T) error {
	if v, ok := any(dst).(Validator); ok {
		return v.Validate()
	}

	if v, ok := any(*dst).(Validator); ok {
		rv := reflect.ValueOf(*dst)
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		return v.Validate()
	}

	return nil
}

type structFieldSpec struct {
	jsonName string
	field    reflect.StructField
	required bool
}

func findMissingRequiredFields(raw json.RawMessage, t reflect.Type, prefix string) []string {
	t = unwrapPointerType(t)
	if t == nil || !typeHasRequiredFields(t, make(map[reflect.Type]bool)) {
		return nil
	}

	switch t.Kind() {
	case reflect.Struct:
		return findMissingStructFields(raw, t, prefix)
	case reflect.Slice, reflect.Array:
		var elems []json.RawMessage
		if err := json.Unmarshal(raw, &elems); err != nil {
			return nil
		}

		var missing []string
		for i, elem := range elems {
			elemPrefix := fmt.Sprintf("%s[%d]", prefix, i)
			if isJSONNull(elem) {
				if t.Elem().Kind() != reflect.Pointer {
					missing = append(missing, elemPrefix)
				}
				continue
			}
			missing = append(missing, findMissingRequiredFields(elem, t.Elem(), elemPrefix)...)
		}
		return missing
	default:
		return nil
	}
}

func findMissingStructFields(raw json.RawMessage, t reflect.Type, prefix string) []string {
	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawFields); err != nil {
		return nil
	}

	var missing []string
	for _, spec := range collectStructFields(t, make(map[reflect.Type]bool), nil) {
		fieldPath := spec.jsonName
		if prefix != "" {
			fieldPath = prefix + "." + spec.jsonName
		}

		rawVal, exists := rawFields[spec.jsonName]
		if !exists || isJSONNull(rawVal) {
			if spec.required {
				missing = append(missing, fieldPath)
			}
			continue
		}

		missing = append(missing, findMissingRequiredFields(rawVal, spec.field.Type, fieldPath)...)
	}

	return missing
}

// collectStructFields 按结构体声明顺序收集参与 JSON 编解码的有效字段，
// 正确展开匿名嵌入结构体并遵循外层字段覆盖内层同名字段的规则。
func collectStructFields(t reflect.Type, visited map[reflect.Type]bool, shadowed map[string]bool) []structFieldSpec {
	t = unwrapPointerType(t)
	if t == nil || t.Kind() != reflect.Struct || hasCustomUnmarshaler(t) || visited[t] {
		return nil
	}
	visited[t] = true
	defer delete(visited, t)

	directNames := make(map[string]bool, len(shadowed))
	for name := range shadowed {
		directNames[name] = true
	}
	for i := range t.NumField() {
		f := t.Field(i)
		jsonName, explicit, skip := parseJSONFieldName(f)
		if skip {
			continue
		}
		if isFlattenedAnonymousStruct(f, explicit) {
			continue
		}
		if !f.IsExported() {
			continue
		}
		directNames[jsonName] = true
	}

	var specs []structFieldSpec
	for i := range t.NumField() {
		f := t.Field(i)
		jsonName, explicit, skip := parseJSONFieldName(f)
		if skip {
			continue
		}

		if isFlattenedAnonymousStruct(f, explicit) {
			specs = append(specs, collectStructFields(f.Type, visited, directNames)...)
			continue
		}

		if !f.IsExported() || shadowed[jsonName] {
			continue
		}

		specs = append(specs, structFieldSpec{
			jsonName: jsonName,
			field:    f,
			required: hasTagOption(f.Tag.Get("ipc"), "required"),
		})
	}

	return specs
}

func typeHasRequiredFields(t reflect.Type, visited map[reflect.Type]bool) bool {
	t = unwrapPointerType(t)
	if t == nil || hasCustomUnmarshaler(t) || visited[t] {
		return false
	}

	switch t.Kind() {
	case reflect.Struct:
		visited[t] = true
		for _, spec := range collectStructFields(t, make(map[reflect.Type]bool), nil) {
			if spec.required || typeHasRequiredFields(spec.field.Type, visited) {
				return true
			}
		}
		return false
	case reflect.Slice, reflect.Array:
		visited[t] = true
		return typeHasRequiredFields(t.Elem(), visited)
	default:
		return false
	}
}

func isFlattenedAnonymousStruct(f reflect.StructField, explicitJSONName bool) bool {
	if !f.Anonymous || explicitJSONName {
		return false
	}

	ft := unwrapPointerType(f.Type)
	return ft != nil && ft.Kind() == reflect.Struct && !hasCustomUnmarshaler(ft)
}

func parseJSONFieldName(f reflect.StructField) (name string, explicit bool, skip bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}

	name, _, _ = strings.Cut(tag, ",")
	if name != "" {
		return name, true, false
	}

	return f.Name, false, false
}

func hasTagOption(tag, target string) bool {
	for opt := range strings.SplitSeq(tag, ",") {
		if strings.TrimSpace(opt) == target {
			return true
		}
	}

	return false
}

func hasCustomUnmarshaler(t reflect.Type) bool {
	if t == nil {
		return false
	}

	if t.Implements(jsonUnmarshalerType) || t.Implements(textUnmarshalerType) {
		return true
	}

	if t.Kind() != reflect.Pointer {
		ptr := reflect.PointerTo(t)
		return ptr.Implements(jsonUnmarshalerType) || ptr.Implements(textUnmarshalerType)
	}

	return false
}

func unwrapPointerType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	return t
}

func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}
