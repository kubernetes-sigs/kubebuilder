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
		// Retained attrs already had ReplaceAttr / group prefix applied in WithAttrs.
		appendFormattedAttr(&attrs, "", attr, &needSep)
	}
	r.Attrs(func(attr slog.Attr) bool {
		attr = applyReplaceAttr(state.replaceAttr, state.groups, attr)
		appendFormattedAttr(&attrs, groupPrefix(state.groups), attr, &needSep)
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
	prefix := groupPrefix(state.groups)
	newAttrs := make([]slog.Attr, 0, len(state.attrs)+len(attrs))
	newAttrs = append(newAttrs, state.attrs...)
	for _, attr := range attrs {
		attr = applyReplaceAttr(state.replaceAttr, state.groups, attr)
		if attr.Key == "" && attr.Value.Equal(slog.Value{}) {
			continue
		}
		newAttrs = append(newAttrs, slog.Attr{
			Key:   prefix + attr.Key,
			Value: attr.Value,
		})
	}
	return &Handler{
		Handler: h.Handler.WithAttrs(attrs),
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
	return &Handler{
		Handler: h.Handler.WithGroup(name),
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

func applyReplaceAttr(replace func([]string, slog.Attr) slog.Attr, groups []string, attr slog.Attr) slog.Attr {
	if replace == nil {
		return attr
	}
	return replace(groups, attr)
}

// appendFormattedAttr writes attr into b, resolving LogValuers, expanding groups,
// and separating adjacent attributes with a space.
func appendFormattedAttr(b *strings.Builder, prefix string, attr slog.Attr, needSep *bool) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	if attr.Value.Kind() == slog.KindGroup {
		children := attr.Value.Group()
		if len(children) == 0 {
			return
		}
		childPrefix := prefix
		if attr.Key != "" {
			childPrefix = prefix + attr.Key + "."
		}
		for _, child := range children {
			appendFormattedAttr(b, childPrefix, child, needSep)
		}
		return
	}
	if *needSep {
		b.WriteByte(' ')
	}
	fmt.Fprintf(b, "%s%s=%v", prefix, attr.Key, attr.Value.Any())
	*needSep = true
}
