package coverage

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAnnotatedSource(t *testing.T) {
	file := &SourceFileAnalysis{Lines: []*SourceLineAnalysis{
		{Contents: []byte("// test\r\n")},
		{Contents: []byte("  x++;\n"), IsActive: true, IsCovered: true, IsCoveredReverted: true},
		{Contents: []byte("revert();"), IsActive: true, IsCoveredReverted: true},
		{Contents: []byte("return;"), IsActive: true},
	}}
	require.Equal(t, "     1 | // test\n+    2 |   x++;\nr    3 | revert();\n-    4 | return;\n", file.AnnotatedSource())
	require.Empty(t, new(SourceFileAnalysis).AnnotatedSource())
}
