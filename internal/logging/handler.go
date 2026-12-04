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

type Handler struct {
	slog.Handler
	l      *log.Logger
	attrs  []slog.Attr
	groups []string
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
	for _, attr := range h.attrs {
		attrs.WriteString(formatAttr(attr))
	}
	prefix := groupPrefix(h.groups)
	r.Attrs(func(attr slog.Attr) bool {
		attrs.WriteString(fmt.Sprintf("%s%s=%v", prefix, attr.Key, attr.Value.Any()))
		return true
	})

	h.l.Println(color, r.Message, attrs.String())
	return nil
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	prefix := groupPrefix(h.groups)
	newAttrs := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	newAttrs = append(newAttrs, h.attrs...)
	for _, attr := range attrs {
		newAttrs = append(newAttrs, slog.Attr{
			Key:   prefix + attr.Key,
			Value: attr.Value,
		})
	}
	return &Handler{
		Handler: h.Handler.WithAttrs(attrs),
		l:       h.l,
		attrs:   newAttrs,
		groups:  append([]string(nil), h.groups...),
	}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	newGroups := make([]string, 0, len(h.groups)+1)
	newGroups = append(newGroups, h.groups...)
	newGroups = append(newGroups, name)
	return &Handler{
		Handler: h.Handler.WithGroup(name),
		l:       h.l,
		attrs:   append([]slog.Attr(nil), h.attrs...),
		groups:  newGroups,
	}
}

func NewHandler(out io.Writer, opts HandlerOptions) *Handler {
	h := &Handler{
		Handler: slog.NewTextHandler(out, &opts.SlogOpts),
		l:       log.New(out, "", 0),
	}

	return h
}

func groupPrefix(groups []string) string {
	if len(groups) == 0 {
		return ""
	}
	return strings.Join(groups, ".") + "."
}

func formatAttr(attr slog.Attr) string {
	return fmt.Sprintf("%s=%v", attr.Key, attr.Value.Any())
}
