/*
Copyright 2026 The Kubernetes Authors.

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
	"bytes"
	"context"
	"log/slog"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Handler", func() {
	var (
		buf     *bytes.Buffer
		handler *Handler
	)

	BeforeEach(func() {
		buf = &bytes.Buffer{}
		handler = NewHandler(buf, HandlerOptions{
			SlogOpts: slog.HandlerOptions{Level: slog.LevelDebug},
		})
	})

	Describe("NewHandler", func() {
		It("returns a handler that writes through the provided writer", func() {
			Expect(handler).NotTo(BeNil())
			Expect(handler.Handler).NotTo(BeNil())
			Expect(handler.l).NotTo(BeNil())
		})
	})

	Describe("Enabled", func() {
		It("reports enabled for levels at or above the configured minimum", func() {
			Expect(handler.Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
			Expect(handler.Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())
		})

		It("reports disabled for levels below the configured minimum", func() {
			infoOnly := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{Level: slog.LevelInfo},
			})
			Expect(infoOnly.Enabled(context.Background(), slog.LevelDebug)).To(BeFalse())
			Expect(infoOnly.Enabled(context.Background(), slog.LevelInfo)).To(BeTrue())
		})
	})

	Describe("Handle", func() {
		DescribeTable("colors the level and writes the message",
			func(level slog.Level, color string) {
				record := slog.NewRecord(time.Now(), level, "hello world", 0)
				Expect(handler.Handle(context.Background(), record)).To(Succeed())

				output := buf.String()
				Expect(output).To(ContainSubstring(color + level.String() + ColorReset))
				Expect(output).To(ContainSubstring("hello world"))
			},
			Entry("debug", slog.LevelDebug, ColorDebug),
			Entry("info", slog.LevelInfo, ColorInfo),
			Entry("warn", slog.LevelWarn, ColorWarn),
			Entry("error", slog.LevelError, ColorError),
		)

		It("appends record attributes to the output", func() {
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "with attrs", 0)
			record.AddAttrs(slog.String("kind", "Captain"), slog.Int("count", 2))

			Expect(handler.Handle(context.Background(), record)).To(Succeed())

			output := buf.String()
			Expect(output).To(ContainSubstring("with attrs"))
			Expect(output).To(ContainSubstring("kind=Captain"))
			Expect(output).To(ContainSubstring("count=2"))
		})

		It("writes the message without attribute key=value pairs when the record has none", func() {
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "plain message", 0)
			Expect(handler.Handle(context.Background(), record)).To(Succeed())

			output := buf.String()
			Expect(output).To(ContainSubstring("plain message"))
			Expect(output).NotTo(ContainSubstring("="))
		})
	})

	Describe("WithAttrs", func() {
		It("returns the same handler when given no attributes", func() {
			Expect(handler.WithAttrs(nil)).To(BeIdenticalTo(handler))
		})

		It("emits retained attributes on the derived handler without changing the original", func() {
			derived := handler.WithAttrs([]slog.Attr{slog.String("k", "v")})

			derivedRecord := slog.NewRecord(time.Now(), slog.LevelInfo, "derived message", 0)
			Expect(derived.Handle(context.Background(), derivedRecord)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("derived message"))
			Expect(buf.String()).To(ContainSubstring("k=v"))

			buf.Reset()
			originalRecord := slog.NewRecord(time.Now(), slog.LevelInfo, "original message", 0)
			Expect(handler.Handle(context.Background(), originalRecord)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("original message"))
			Expect(buf.String()).NotTo(ContainSubstring("k=v"))
		})

		It("separates retained attributes from record attributes", func() {
			derived := handler.WithAttrs([]slog.Attr{slog.String("k", "v")})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "message", 0)
			record.AddAttrs(slog.String("kind", "Captain"))

			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("k=v kind=Captain"))
			Expect(buf.String()).NotTo(ContainSubstring("k=vkind=Captain"))
		})

		It("expands retained group attributes like WithGroup", func() {
			derived := handler.WithAttrs([]slog.Attr{
				slog.Group("g", slog.String("k", "v")),
			})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "grouped attrs", 0)
			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("g.k=v"))
			Expect(buf.String()).NotTo(ContainSubstring("g=["))
		})

		It("applies ReplaceAttr to retained attributes", func() {
			withReplace := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{
					Level: slog.LevelDebug,
					ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
						if attr.Key == "k" {
							return slog.String("renamed", attr.Value.String())
						}
						return attr
					},
				},
			})
			derived := withReplace.WithAttrs([]slog.Attr{slog.String("k", "v")})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "replaced", 0)
			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("renamed=v"))
			Expect(buf.String()).NotTo(ContainSubstring("k=v"))
		})

		It("resolves LogValuer values before formatting", func() {
			derived := handler.WithAttrs([]slog.Attr{
				slog.Any("k", resolvingValue("raw")),
			})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "resolved value", 0)
			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("k=resolved"))
			Expect(buf.String()).NotTo(ContainSubstring("k=raw"))
		})

		It("resolves LogValuers before ReplaceAttr so typed accessors do not panic", func() {
			withReplace := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{
					Level: slog.LevelDebug,
					ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
						if attr.Key == "n" {
							return slog.Int64("n", attr.Value.Int64())
						}
						return attr
					},
				},
			})
			derived := withReplace.WithAttrs([]slog.Attr{
				slog.Any("n", intLogValuer{}),
			})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "typed replace", 0)
			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("n=42"))
		})

		It("runs ReplaceAttr only once for retained attributes", func() {
			calls := 0
			withReplace := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{
					Level: slog.LevelDebug,
					ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
						if attr.Key == "n" {
							calls++
							return slog.Int("n", calls)
						}
						return attr
					},
				},
			})
			derived := withReplace.WithAttrs([]slog.Attr{slog.Int("n", 0)})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "once", 0)
			record.AddAttrs(slog.String("kind", "Captain"))
			Expect(derived.Handle(context.Background(), record)).To(Succeed())
			Expect(calls).To(Equal(1))
			Expect(buf.String()).To(ContainSubstring("n=1 kind=Captain"))
		})

		It("preserves nonzero attributes that have an empty key", func() {
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "empty key", 0)
			record.AddAttrs(slog.String("", "v"))
			Expect(handler.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("=v"))
		})

		It("drops attributes removed by ReplaceAttr", func() {
			withReplace := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{
					Level: slog.LevelDebug,
					ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
						if attr.Key == "drop" {
							return slog.Attr{}
						}
						return attr
					},
				},
			})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "removed", 0)
			record.AddAttrs(slog.String("drop", "x"), slog.String("keep", "y"))
			Expect(withReplace.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("keep=y"))
			Expect(buf.String()).NotTo(ContainSubstring("drop="))
		})
	})

	Describe("WithGroup", func() {
		It("returns the same handler when the group name is empty", func() {
			Expect(handler.WithGroup("")).To(BeIdenticalTo(handler))
		})

		It("qualifies attributes on the derived handler without changing the original", func() {
			derived := handler.WithGroup("group")

			derivedRecord := slog.NewRecord(time.Now(), slog.LevelInfo, "grouped message", 0)
			derivedRecord.AddAttrs(slog.String("k", "v"))
			Expect(derived.Handle(context.Background(), derivedRecord)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("grouped message"))
			Expect(buf.String()).To(ContainSubstring("group.k=v"))

			buf.Reset()
			originalRecord := slog.NewRecord(time.Now(), slog.LevelInfo, "ungrouped message", 0)
			originalRecord.AddAttrs(slog.String("k", "v"))
			Expect(handler.Handle(context.Background(), originalRecord)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("ungrouped message"))
			Expect(buf.String()).To(ContainSubstring("k=v"))
			Expect(buf.String()).NotTo(ContainSubstring("group.k=v"))
		})

		It("applies ReplaceAttr to record group members", func() {
			withReplace := NewHandler(buf, HandlerOptions{
				SlogOpts: slog.HandlerOptions{
					Level: slog.LevelDebug,
					ReplaceAttr: func(groups []string, attr slog.Attr) slog.Attr {
						if attr.Key == "k" && len(groups) == 1 && groups[0] == "g" {
							return slog.String("renamed", attr.Value.String())
						}
						return attr
					},
				},
			})
			record := slog.NewRecord(time.Now(), slog.LevelInfo, "group replace", 0)
			record.AddAttrs(slog.Group("g", slog.String("k", "v")))
			Expect(withReplace.Handle(context.Background(), record)).To(Succeed())
			Expect(buf.String()).To(ContainSubstring("g.renamed=v"))
			Expect(buf.String()).NotTo(ContainSubstring("g.k=v"))
		})
	})
})

type resolvingValue string

func (resolvingValue) LogValue() slog.Value {
	return slog.StringValue("resolved")
}

type intLogValuer struct{}

func (intLogValuer) LogValue() slog.Value {
	return slog.Int64Value(42)
}
