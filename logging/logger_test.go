package logging

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/crytic/medusa/logging/colors"
	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestAddAndRemoveWriter will test to Logger.AddWriter and Logger.RemoveWriter functions to ensure that they work as expected.
func TestAddAndRemoveWriter(t *testing.T) {
	// Create a base logger
	logger := NewLogger(zerolog.InfoLevel)

	// Add three types of writers
	// 1. Unstructured and colorized output to stdout
	logger.AddWriter(os.Stdout, UNSTRUCTURED, true)
	// 2. Unstructured and non-colorized output to stderr
	logger.AddWriter(os.Stderr, UNSTRUCTURED, false)
	// 3. Structured output to stdin
	logger.AddWriter(os.Stdin, STRUCTURED, false)

	// We should expect the underlying data structures are correctly updated
	assert.Equal(t, len(logger.unstructuredWriters), 1)
	assert.Equal(t, len(logger.unstructuredColorWriters), 1)
	assert.Equal(t, len(logger.structuredWriters), 1)

	// Try to add duplicate writers
	logger.AddWriter(os.Stdout, UNSTRUCTURED, true)
	logger.AddWriter(os.Stderr, UNSTRUCTURED, false)
	logger.AddWriter(os.Stdin, STRUCTURED, false)

	// Ensure that the lengths of the lists have not changed
	assert.Equal(t, len(logger.unstructuredWriters), 1)
	assert.Equal(t, len(logger.unstructuredColorWriters), 1)
	assert.Equal(t, len(logger.structuredWriters), 1)

	// Remove each writer
	logger.RemoveWriter(os.Stdout, UNSTRUCTURED, true)
	logger.RemoveWriter(os.Stderr, UNSTRUCTURED, false)
	logger.RemoveWriter(os.Stdin, STRUCTURED, false)

	// We should expect the underlying data structures are correctly updated
	assert.Equal(t, len(logger.unstructuredWriters), 0)
	assert.Equal(t, len(logger.unstructuredColorWriters), 0)
	assert.Equal(t, len(logger.structuredWriters), 0)
}

// TestSubLoggerContextPreservedWhenUpdatingWriters covers writer changes in each output format.
func TestSubLoggerContextPreservedWhenUpdatingWriters(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name    string
		format  LogFormat
		colored bool
	}{
		{name: "structured", format: STRUCTURED},
		{name: "plain", format: UNSTRUCTURED},
		{name: "colored", format: UNSTRUCTURED, colored: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			t.Run("FirstWriter", func(t *testing.T) {
				// A sub-logger created before any writers are added should keep its module field.
				var first bytes.Buffer
				logger := NewLogger(zerolog.DebugLevel)
				subLogger := logger.NewSubLogger("module", "test-module")
				subLogger.AddWriter(&first, test.format, test.colored)
				subLogger.Debug("after adding the first writer")
				assertSubLoggerContext(t, first.String(), test.format)
			})

			t.Run("AddWriter", func(t *testing.T) {
				// Use debug level so the plain and colored writers display the module field.
				var existing, added bytes.Buffer
				logger := NewLogger(zerolog.DebugLevel)
				logger.AddWriter(&existing, test.format, test.colored)
				subLogger := logger.NewSubLogger("module", "test-module")
				subLogger.Debug("before adding a writer")
				assertSubLoggerContext(t, existing.String(), test.format)
				existing.Reset()

				// Both the existing writer and the new writer should receive the module field.
				subLogger.AddWriter(&added, test.format, test.colored)
				subLogger.Debug("after adding a writer")
				assertSubLoggerContext(t, existing.String(), test.format)
				assertSubLoggerContext(t, added.String(), test.format)
			})

			t.Run("RemoveWriter", func(t *testing.T) {
				// Give the sub-logger two inherited writers so one remains after removal.
				var remaining, removed bytes.Buffer
				logger := NewLogger(zerolog.DebugLevel)
				logger.AddWriter(&removed, test.format, test.colored)
				logger.AddWriter(&remaining, test.format, test.colored)
				subLogger := logger.NewSubLogger("module", "test-module")
				subLogger.Debug("before removing a writer")
				assertSubLoggerContext(t, remaining.String(), test.format)
				assertSubLoggerContext(t, removed.String(), test.format)
				remaining.Reset()
				removed.Reset()

				// Only the remaining writer should receive the next message and its module field.
				subLogger.RemoveWriter(&removed, test.format, test.colored)
				subLogger.Debug("after removing a writer")
				assertSubLoggerContext(t, remaining.String(), test.format)
				assert.Empty(t, removed.String())

				// A sub-logger derived after the last writer is removed still inherits context and timestamping.
				subLogger.RemoveWriter(&remaining, test.format, test.colored)
				replacementLogger := subLogger.NewSubLogger("component", "worker")
				replacementLogger.AddWriter(&removed, test.format, test.colored)
				replacementLogger.Debug("after replacing all writers")
				assertSubLoggerContext(t, removed.String(), test.format)
			})
		})
	}
}

// assertSubLoggerContext checks the module field in JSON and console output.
func assertSubLoggerContext(t *testing.T, output string, format LogFormat) {
	t.Helper()

	if format == STRUCTURED {
		var entry struct {
			Module string `json:"module"`
			Time   int64  `json:"time"`
		}
		require.NoError(t, json.Unmarshal([]byte(output), &entry))
		assert.Equal(t, "test-module", entry.Module)
		assert.Positive(t, entry.Time)
		assert.Equal(t, 1, strings.Count(output, `"time":`))
		return
	}

	// Colored output can have ANSI escape sequences between the field name and value.
	assert.Contains(t, output, "module=")
	assert.Contains(t, output, "test-module")
}

// TestDisabledColors verifies the behavior of the unstructured colored logger when colors are disabled,
// ensuring that it does not output colors when the color feature is turned off.
func TestDisabledColors(t *testing.T) {
	// Create a base logger
	logger := NewLogger(zerolog.InfoLevel)

	// Add colorized logger
	var buf bytes.Buffer
	logger.AddWriter(&buf, UNSTRUCTURED, true)

	// We should expect the underlying data structures are correctly updated
	assert.Equal(t, len(logger.unstructuredColorWriters), 1)

	// Disable colors and log msg
	colors.DisableColor()
	logger.Info("foo")

	// Ensure that msg doesn't include colors afterwards (it is bolded)
	prefix := fmt.Sprintf("%s \033[1m%s\033[0m", colors.LEFT_ARROW, "foo")

	_, _, ok := strings.Cut(buf.String(), prefix)
	assert.True(t, ok)
}
