package cherryString

import (
	"encoding/json"
	"strconv"
	goStrings "strings"
)

// CutLastString 截取字符串中最后一段，以@beginChar开始,@endChar结束的字符
// @text 文本
// @beginChar 开始
func CutLastString(text, beginChar, endChar string) string {
	if text == "" || beginChar == "" || endChar == "" {
		return ""
	}

	textRune := []rune(text)

	beginIndex := goStrings.LastIndex(text, beginChar)
	endIndex := goStrings.LastIndex(text, endChar)
	if endIndex < 0 || endIndex < beginIndex {
		endIndex = len(textRune)
	}

	return string(textRune[beginIndex+1 : endIndex])
}

func IsBlank(value string) bool {
	return value == ""
}

func IsNotBlank(value string) bool {
	return value != ""
}

func ToUint(value string, def ...uint) (uint, bool) {
	val, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return uint(val), true
}

func ToUintD(value string, def ...uint) uint {
	val, _ := ToUint(value, def...)
	return val
}

func ToUint64(value string, def ...uint64) (uint64, bool) {
	val, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return val, true
}

func ToUint64D(value string, def ...uint64) uint64 {
	val, _ := ToUint64(value, def...)
	return val
}

func ToUint32(value string, def ...uint32) (uint32, bool) {
	val, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return uint32(val), true
}

func ToUint32D(value string, def ...uint32) uint32 {
	val, _ := ToUint32(value, def...)
	return val
}

func ToInt(value string, def ...int) (int, bool) {
	val, err := strconv.Atoi(value)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return val, true
}

func ToIntD(value string, def ...int) int {
	val, _ := ToInt(value, def...)
	return val
}

func ToInt32(value string, def ...int32) (int32, bool) {
	val, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return int32(val), true
}

func ToInt32D(value string, def ...int32) int32 {
	val, _ := ToInt32(value, def...)
	return val
}

func ToInt64(value string, def ...int64) (int64, bool) {
	val, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return val, true
}

func ToInt64D(value string, def ...int64) int64 {
	val, _ := ToInt64(value, def...)
	return val
}

func ToBool(value string, def ...bool) (bool, bool) {
	val, err := strconv.ParseBool(value)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return false, false
	}
	return val, true
}

func ToBoolD(value string, def ...bool) bool {
	val, _ := ToBool(value, def...)
	return val
}

func ToFloat32(value string, def ...float32) (float32, bool) {
	val, err := strconv.ParseFloat(value, 32)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return float32(val), true
}

func ToFloat32D(value string, def ...float32) float32 {
	val, _ := ToFloat32(value, def...)
	return val
}

func ToFloat64(value string, def ...float64) (float64, bool) {
	val, err := strconv.ParseFloat(value, 64)
	if err != nil {
		if len(def) > 0 {
			return def[0], false
		}
		return 0, false
	}
	return val, true
}

func ToFloat64D(value string, def ...float64) float64 {
	val, _ := ToFloat64(value, def...)
	return val
}

func ToString(value interface{}) string {
	ret := ""

	if value == nil {
		return ret
	}

	switch t := value.(type) {
	case string:
		ret = t
	case int:
		ret = strconv.Itoa(t)
	case int8:
		ret = strconv.FormatInt(int64(t), 10)
	case int16:
		ret = strconv.FormatInt(int64(t), 10)
	case int32:
		ret = strconv.Itoa(int(t))
	case int64:
		ret = strconv.FormatInt(t, 10)
	case uint:
		ret = strconv.FormatUint(uint64(t), 10)
	case uint8:
		ret = strconv.FormatUint(uint64(t), 10)
	case uint16:
		ret = strconv.FormatUint(uint64(t), 10)
	case uint32:
		ret = strconv.FormatUint(uint64(t), 10)
	case uint64:
		ret = strconv.FormatUint(t, 10)
	case float32:
		ret = strconv.FormatFloat(float64(t), 'g', -1, 32)
	case float64:
		ret = strconv.FormatFloat(t, 'g', -1, 64)
	case bool:
		ret = strconv.FormatBool(t)
	default:
		v, _ := json.Marshal(t)
		ret = string(v)
	}

	return ret
}

func ToStringSlice(val []interface{}) []string {
	var result []string
	for _, item := range val {
		v, ok := item.(string)
		if ok {
			result = append(result, v)
		}
	}
	return result
}

func SplitIndex(s, sep string, index int) (string, bool) {
	ret := goStrings.Split(s, sep)
	if index < 0 || index >= len(ret) {
		return "", false
	}
	return ret[index], true
}
