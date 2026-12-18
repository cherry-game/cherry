package cherryReflect

import (
	"fmt"
	"testing"
)

type FunStruct struct {
}

func (f *FunStruct) A() string {
	return "A method"
}

func test1111() {}

func TestGetFuncName(t *testing.T) {
	f := &FunStruct{}

	if got := GetFuncName(f.A); got == "" {
		t.Fatal("GetFuncName(method) returned empty string")
	}
	if got := GetFuncName(test1111); got == "" {
		t.Fatal("GetFuncName(func) returned empty string")
	}

	// Non-function input is rejected with a panic.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("GetFuncName(non-func) should panic")
			}
		}()
		GetFuncName(f)
	}()
}

func TestIsPtr(t *testing.T) {
	fmt.Println(IsPtr(nil))
}

func TestIsNotPtr(t *testing.T) {
	s := &FunStruct{}
	fmt.Println(IsNotPtr(s))
}
