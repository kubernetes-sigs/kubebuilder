/*
Copyright 2025 The Kubernetes authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package logging

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"strings"
)

const (
	ColorReset = "\033[0m"
	ColorError = "\033[31m"
	ColorWarn  = "\033[33m"
	ColorInfo  = "\033[36m"
	ColorDebug = "\033[32m"
)

type HandlerOptions struct {
	SlogOpts slog.HandlerOptions
}

// handlerState holds non-comparable fields behind a pointer so Handler stays
// comparable (go-apidiff: "Handler: old is comparable, new is not").
type handlerState struct {
	// attrs are resolved, ReplaceAttr-applied leaf attributes with group
	// prefixes already baked into Key.
	attrs       []slog.Attr
	groups      []string
	replaceAttr func(groups []string, a slog.Attr) slog.Attr
}

type Handler struct {
	slog.Handler
	l     *log.Logger
	state *handlerState
}

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.Handler.Enabled(ctx, level)
}

func (h *Handler) Handle(_ context.Context, r slog.Record) error {
	var color string
	switch r.Level {
	case slog.LevelDebug:
		color = ColorDebug + r.Level.String() + ColorReset
	case slog.LevelInfo:
		color = ColorInfo + r.Level.String() + ColorReset
	case slog.LevelWarn:
		color = ColorWarn + r.Level.String() + ColorReset
	case slog.LevelError:
		color = ColorError + r.Level.String() + ColorReset
	}

	var attrs strings.Builder
	state := h.handlerState()
	needSep := false
	for _, attr := range state.attrs {
		appendLeafAttr(&attrs, attr, &needSep)
	}
	r.Attrs(func(attr slog.Attr) bool {
		emitAttr(&attrs, state.replaceAttr, state.groups, attr, &needSep)
		return true
	})

	h.l.Println(color, r.Message, attrs.String())
	return nil
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	state := h.handlerState()
	newAttrs := make([]slog.Attr, 0, len(state.attrs)+len(attrs))
	newAttrs = append(newAttrs, state.attrs...)
	for _, attr := range attrs {
		newAttrs = collectLeafAttrs(state.replaceAttr, state.groups, attr, newAttrs)
	}
	// Reuse h.Handler instead of calling WithAttrs on it. Attributes are stored
	// and emitted from local state; deriving the wrapped TextHandler would
	// resolve values and run ReplaceAttr a second time for an unused copy.
	return &Handler{
		Handler: h.Handler,
		l:       h.l,
		state: &handlerState{
			attrs:       newAttrs,
			groups:      append([]string(nil), state.groups...),
			replaceAttr: state.replaceAttr,
		},
	}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	state := h.handlerState()
	newGroups := make([]string, 0, len(state.groups)+1)
	newGroups = append(newGroups, state.groups...)
	newGroups = append(newGroups, name)
	// Reuse h.Handler; group qualification is tracked in local state only.
	return &Handler{
		Handler: h.Handler,
		l:       h.l,
		state: &handlerState{
			attrs:       append([]slog.Attr(nil), state.attrs...),
			groups:      newGroups,
			replaceAttr: state.replaceAttr,
		},
	}
}

func NewHandler(out io.Writer, opts HandlerOptions) *Handler {
	h := &Handler{
		Handler: slog.NewTextHandler(out, &opts.SlogOpts),
		l:       log.New(out, "", 0),
		state: &handlerState{
			replaceAttr: opts.SlogOpts.ReplaceAttr,
		},
	}

	return h
}

func (h *Handler) handlerState() *handlerState {
	if h.state == nil {
		return &handlerState{}
	}
	return h.state
}

func groupPrefix(groups []string) string {
	if len(groups) == 0 {
		return ""
	}
	return strings.Join(groups, ".") + "."
}

// emitAttr resolves values, traverses groups, then calls ReplaceAttr on leaves.
func emitAttr(
	b *strings.Builder,
	replace func([]string, slog.Attr) slog.Attr,
	groups []string,
	attr slog.Attr,
	needSep *bool,
) {
	for _, leaf := range collectLeafAttrs(replace, groups, attr, nil) {
		appendLeafAttr(b, leaf, needSep)
	}
}

// collectLeafAttrs resolves LogValuers, expands groups before replacement, and
// applies ReplaceAttr only to non-group leaves (slog contract). Returned attrs
// have group prefixes baked into Key and resolved values.
func collectLeafAttrs(
	replace func([]string, slog.Attr) slog.Attr,
	groups []string,
	attr slog.Attr,
	out []slog.Attr,
) []slog.Attr {
	attr.Value = attr.Value.Resolve()
	if attr.Value.Kind() == slog.KindGroup {
		children := attr.Value.Group()
		if len(children) == 0 {
			return out
		}
		nextGroups := groups
		if attr.Key != "" {
			nextGroups = make([]string, 0, len(groups)+1)
			nextGroups = append(nextGroups, groups...)
			nextGroups = append(nextGroups, attr.Key)
		}
		for _, child := range children {
			out = collectLeafAttrs(replace, nextGroups, child, out)
		}
		return out
	}

	if replace != nil {
		attr = replace(groups, attr)
	}
	// Resolve again in case ReplaceAttr returned a LogValuer or group.
	attr.Value = attr.Value.Resolve()
	if attr.Value.Kind() == slog.KindGroup {
		return collectLeafAttrs(nil, groups, attr, out)
	}
	// Drop only a fully zero Attr (ReplaceAttr removal). An empty key with a
	// nonzero value is valid and must be kept.
	if attr.Equal(slog.Attr{}) {
		return out
	}
	return append(out, slog.Attr{
		Key:   groupPrefix(groups) + attr.Key,
		Value: attr.Value,
	})
}

func appendLeafAttr(b *strings.Builder, attr slog.Attr, needSep *bool) {
	if attr.Equal(slog.Attr{}) {
		return
	}
	if *needSep {
		b.WriteByte(' ')
	}
	fmt.Fprintf(b, "%s=%v", attr.Key, attr.Value.Any())
	*needSep = true
}
