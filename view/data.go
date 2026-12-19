package view

import (
	"reflect"
	"strings"
)

// mergeData 按「View 显式数据 > Config.Globals」优先级合并出新的 map（不修改任何入参）。
// Globals 为空时原样返回 data，保持 struct 方法与既有行为。
func mergeData(globals map[string]any, data any) (any, error) {
	if len(globals) == 0 {
		return data, nil
	}
	// P-15：按 Globals + 显式 data 规模预分配，减少 map 扩容。
	capHint := len(globals)
	if m, ok := data.(map[string]any); ok {
		capHint += len(m)
	} else if data != nil {
		t := reflect.TypeOf(data)
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() == reflect.Struct {
			capHint += t.NumField()
		}
	}
	out := make(map[string]any, capHint)
	for k, v := range globals {
		out[k] = v
	}
	if data == nil {
		return out, nil
	}
	if m, ok := data.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
		return out, nil
	}
	rv := reflect.ValueOf(data)
	for rv.Kind() == reflect.Interface || rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return out, nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, errConfigInvalid("Globals 合并要求 map 键为字符串", nil)
		}
		iter := rv.MapRange()
		for iter.Next() {
			out[iter.Key().String()] = iter.Value().Interface()
		}
		return out, nil
	case reflect.Struct:
		for _, sf := range reflect.VisibleFields(rv.Type()) {
			if !sf.IsExported() {
				continue
			}
			if sf.Anonymous {
				ft := sf.Type
				for ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					continue
				}
			}
			fv, err := rv.FieldByIndexErr(sf.Index)
			if err != nil || !fv.IsValid() || !fv.CanInterface() {
				continue
			}
			out[sf.Name] = fv.Interface()
			// v1.7.7 P3-4：保留 json/db 标签别名，Globals 合并后模板仍可按标签取值。
			for _, tagKey := range []string{"json", "db"} {
				tag := sf.Tag.Get(tagKey)
				if tag == "" || tag == "-" {
					continue
				}
				name := strings.Split(tag, ",")[0]
				if name == "" || name == "-" {
					continue
				}
				out[name] = fv.Interface()
			}
		}
		return out, nil
	default:
		return nil, errConfigInvalid("Globals 只能与 nil/map/struct 数据合并", nil)
	}
}
