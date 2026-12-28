package frontend

import (
	"github.com/darianmavgo/gomium/internal/wazero/internal/engine/wazevo/ssa"
	"github.com/darianmavgo/gomium/internal/wazero/internal/wasm"
)

func FunctionIndexToFuncRef(idx wasm.Index) ssa.FuncRef {
	return ssa.FuncRef(idx)
}
