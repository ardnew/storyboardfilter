package main

// #cgo pkg-config: libxml-2.0
// #include <stdlib.h>
// int storyboard_revert(const char *baseline_file, const char *modified_file,
//                       const char **ignore_xpaths, int n,
//                       const char *output_file, int reorder);
import "C"

import (
	"fmt"
	"os"
	"unsafe"
)

// revertStoryboard reverts unimportant changes in modifiedFile back to their
// baselineFile values for all nodes/attributes selected by ignoreXPaths. When
// reorder is true, element children are also reordered to match the baseline
// document order. Returns the cleaned XML content.
func revertStoryboard(baselineFile, modifiedFile string, ignoreXPaths []string, reorder bool) ([]byte, error) {
	cBaseline := C.CString(baselineFile)
	defer C.free(unsafe.Pointer(cBaseline))
	cModified := C.CString(modifiedFile)
	defer C.free(unsafe.Pointer(cModified))

	// Build a C array of XPath expression strings.
	cXPaths := make([]*C.char, len(ignoreXPaths))
	for i, xpath := range ignoreXPaths {
		cs := C.CString(xpath)
		defer C.free(unsafe.Pointer(cs))
		cXPaths[i] = cs
	}

	var xpathPtr **C.char
	if len(cXPaths) > 0 {
		xpathPtr = (**C.char)(unsafe.Pointer(&cXPaths[0]))
	}

	// Write cleaned output to a temp file so the C library can serialize it.
	outFile, err := os.CreateTemp("", "storyboard-out-*.storyboard")
	if err != nil {
		return nil, fmt.Errorf("creating output temp file: %w", err)
	}
	outName := outFile.Name()
	outFile.Close()
	defer os.Remove(outName)

	cOut := C.CString(outName)
	defer C.free(unsafe.Pointer(cOut))

	cReorder := C.int(0)
	if reorder {
		cReorder = 1
	}

	ret := C.storyboard_revert(cBaseline, cModified, xpathPtr, C.int(len(cXPaths)), cOut, cReorder)
	if ret != 0 {
		return nil, fmt.Errorf("storyboard_revert failed (exit %d)", int(ret))
	}

	return os.ReadFile(outName)
}
