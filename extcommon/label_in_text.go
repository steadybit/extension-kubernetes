// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package extcommon

import (
	"strings"
	"unicode"
)

// labelInText returns a target type label for use inside a sentence: an ordinary word like
// "Deployment" becomes "deployment", while a word with a capital inside ("StatefulSet",
// "DaemonSet") keeps its spelling.
func labelInText(label string) string {
	if label == "" || strings.IndexFunc(label[1:], unicode.IsUpper) >= 0 {
		return label
	}
	return strings.ToLower(label[:1]) + label[1:]
}
