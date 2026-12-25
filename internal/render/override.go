package render

// ApplyMergePatch 按 RFC 7396 JSON Merge Patch 语义将 patch 深度合并到 target。
// 两个输入 map 均不会被原地修改；对象递归合并，值为 nil 的键被删除，其余类型整体替换。
func ApplyMergePatch(target, patch map[string]any) map[string]any {
	result := cloneMap(target)
	if len(patch) == 0 {
		return result
	}
	return mergeObject(result, patch)
}

func mergeObject(dst, patch map[string]any) map[string]any {
	if dst == nil {
		dst = make(map[string]any, len(patch))
	}
	for k, v := range patch {
		if v == nil {
			delete(dst, k)
			continue
		}
		if patchObj, ok := v.(map[string]any); ok {
			var dstObj map[string]any
			if existing, ok := dst[k].(map[string]any); ok {
				dstObj = existing
			} else {
				dstObj = make(map[string]any, len(patchObj))
			}
			dst[k] = mergeObject(dstObj, patchObj)
			continue
		}
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneValue(v)
	}
	return dst
}

func cloneSlice(src []any) []any {
	if src == nil {
		return nil
	}
	dst := make([]any, len(src))
	for i, v := range src {
		dst[i] = cloneValue(v)
	}
	return dst
}

func cloneValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return cloneMap(tv)
	case []any:
		return cloneSlice(tv)
	default:
		return v
	}
}
