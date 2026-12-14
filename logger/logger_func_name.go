package cherryLogger

import (
	"strings"

	"go.uber.org/zap/zapcore"
)

// trimFunctionNameCore rewrites the recorded caller function name to its short
// form before the entry reaches the encoder, so both the console and JSON
// encoders emit "actor.(*System).callWaitSameNode" instead of the full import
// path. It only changes the value used for the "func" key; caller file:line is
// left untouched.
type trimFunctionNameCore struct {
	zapcore.Core
}

func newTrimFunctionNameCore(core zapcore.Core) zapcore.Core {
	return trimFunctionNameCore{Core: core}
}

func (c trimFunctionNameCore) With(fields []zapcore.Field) zapcore.Core {
	return trimFunctionNameCore{Core: c.Core.With(fields)}
}

func (c trimFunctionNameCore) Check(ent zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(ent.Level) {
		return ce.AddCore(ent, c)
	}

	return ce
}

func (c trimFunctionNameCore) Write(ent zapcore.Entry, fields []zapcore.Field) error {
	ent.Caller.Function = shortFunctionName(ent.Caller.Function)
	return c.Core.Write(ent, fields)
}

// shortFunctionName keeps only the final symbol segment of a runtime function
// name: "github.com/cherry-game/cherry.(*Application).Startup" becomes
// "Startup". Closures yield their final segment too (e.g. "func1"), which is
// intentionally short at the cost of context.
func shortFunctionName(name string) string {
	if name == "" {
		return ""
	}

	if index := strings.LastIndexByte(name, '.'); index >= 0 && index < len(name)-1 {
		return name[index+1:]
	}

	return name
}
