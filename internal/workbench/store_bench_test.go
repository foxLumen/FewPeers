package workbench

import (
	"fmt"
	"strings"
	"testing"

	"fewpeers/internal/agent"
)

// Each synthetic conversation has one short prompt, one file and two answers.
// Time only the snapshot and one durable user action, with no live model calls.
func BenchmarkLocalHistory(b *testing.B)   { benchmarkHistory(b, Open) }
func BenchmarkDesktopHistory(b *testing.B) { benchmarkHistory(b, OpenDesktop) }
func benchmarkHistory(b *testing.B, open func(string) (*Store, error)) {
	for _, n := range []int{250, 1000} {
		b.Run(fmt.Sprintf("chats-%d", n), func(b *testing.B) {
			s, err := open(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			err = s.change(func(st *State) error {
				for i := 0; i < n; i++ {
					turn := Turn{ID: newID(), Prompt: "请帮忙做一份活动计划", At: timestamp()}
					turn.Files = append(turn.Files, agent.Material{Name: "安排.txt", Text: strings.Repeat("费用与参与人数待确认。", 50)})
					for _, target := range []agent.Target{ds, zai} {
						turn.Replies = append(turn.Replies, Reply{ID: newID(), Target: target, Status: "done", Text: strings.Repeat("确认时间、场地以及嘉宾的安排。\n", 50)})
					}
					st.Chats = append(st.Chats, Chat{ID: newID(), ProjectID: st.Projects[0].ID, Title: fmt.Sprintf("活动 %d", i), Turns: []Turn{turn}})
				}
				return nil
			})
			if err != nil {
				b.Fatal(err)
			}
			id := s.State().Chats[n-1].ID
			b.Run("snapshot", func(b *testing.B) {
				for b.Loop() {
					if len(s.State().Chats) != n {
						b.Fatal("history lost")
					}
				}
				b.ReportMetric(float64(len(s.raw)), "bytes/file")
			})
			b.Run("pin", func(b *testing.B) {
				for b.Loop() {
					if err := s.EditChat(id, "pin", ""); err != nil {
						b.Fatal(err)
					}
				}
				b.ReportMetric(float64(len(s.raw)), "bytes/file")
			})
		})
	}
}
