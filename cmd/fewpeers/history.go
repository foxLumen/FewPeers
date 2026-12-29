package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

// Temporary handles bind to an exact workspace AND canonical folder. Refreshing
// another route must not invalidate a history preview in progress.
type choice struct {
	project, workspace, folder string
	session                    agent.Session
	resumeTarget               agent.Target
	previewed                  bool
	fingerprint                [sha256.Size]byte
	created                    time.Time
}
type picker struct {
	mu    sync.Mutex
	items map[string]choice
}

var expired = errors.New("历史列表已更新，请重新选择")

const maxChoices = 2048

func (p *picker) get(project, workspace, key string, preview bool) (choice, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	c, ok := p.items[key]
	if !ok || c.project != project || c.workspace != workspace || (preview && !c.previewed) || time.Since(c.created) > 30*time.Minute {
		return choice{}, expired
	}
	return c, nil
}
func (p *picker) prune(add int) {
	if p.items == nil {
		p.items = make(map[string]choice)
	}
	for k, c := range p.items {
		if time.Since(c.created) > 30*time.Minute {
			delete(p.items, k)
		}
	}
	// Evict a batch in one pass. A background title refresh should not
	// displace an open, verified preview while unused handles remain.
	if excess := len(p.items) + add - maxChoices; excess > 0 {
		keys := make([]string, 0, len(p.items))
		for key := range p.items {
			keys = append(keys, key)
		}
		slices.SortFunc(keys, func(a, b string) int {
			left, right := p.items[a], p.items[b]
			if left.previewed != right.previewed {
				if left.previewed {
					return 1
				}
				return -1
			}
			return left.created.Compare(right.created)
		})
		for _, key := range keys[:min(excess, len(keys))] {
			delete(p.items, key)
		}
	}
}

func (b *bridge) list(project, workspace, route string, days int) (data, error) {
	if days != 0 && days != 1 && days != 3 && days != 7 {
		return nil, errInput
	}
	var sessions []agent.Session
	var limited bool
	var directory string
	err := b.withWorkspace(project, workspace, func(ctx context.Context, folder string) error {
		directory = folder
		var err error
		sessions, limited, err = b.local.List(ctx, route, folder)
		return err
	})
	if err != nil {
		return nil, err
	}
	state := b.store.State()
	now := time.Now()
	threshold := now.Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
	b.catalog.mu.Lock()
	defer b.catalog.mu.Unlock()
	b.catalog.prune(min(len(sessions), agent.MaxHistoryTitles))
	items := []data{}
	for _, s := range sessions {
		if len(items) >= agent.MaxHistoryTitles {
			limited = true
			break
		}
		if s.Target.Route != route || s.NativeID == "" || days > 0 && (s.Updated < threshold || s.Updated > now.Add(5*time.Minute).UnixMilli()) {
			continue
		}
		key := rand.Text()
		b.catalog.items[key] = choice{project: project, workspace: workspace, folder: directory, session: s, created: now}
		item := data{"key": key, "title": s.Title, "updated": s.Updated, "route": route}
		if id := state.FindOpenSession(project, workspace, s); id != "" {
			item["chatID"] = id
		}
		items = append(items, item)
	}
	return data{"items": items, "limited": limited}, nil
}

func (b *bridge) readChoice(c choice) (agent.Session, error) {
	var item agent.Session
	err := b.withWorkspace(c.project, c.workspace, func(ctx context.Context, folder string) error {
		if c.folder != folder {
			return expired
		}
		var err error
		item, err = b.local.Read(ctx, c.session, folder)
		return err
	})
	if err != nil {
		return item, err
	}
	if item.NativeID != c.session.NativeID || item.Target.Route != c.session.Target.Route {
		return item, expired
	}
	if !workbench.ValidHistoryPreview(item) {
		return agent.Session{}, errors.New("原应用返回的消息或图片不符合要求，请在原应用中查看")
	}
	return item, nil
}

// Bind the entire preview (including public steps and pictures), without
// retaining megabytes of image data in each temporary list handle.
func historyFingerprint(item agent.Session) [sha256.Size]byte {
	item.Title, item.Updated = "", 0
	encoded, _ := json.Marshal(item)
	return sha256.Sum256(encoded)
}

func (b *bridge) preview(project, workspace, key string) (data, error) {
	c, err := b.catalog.get(project, workspace, key, false)
	if err != nil {
		return nil, err
	}
	candidate, err := b.readChoice(c)
	if err != nil {
		return nil, err
	}
	c.fingerprint = historyFingerprint(candidate)
	c.created = time.Now()
	b.catalog.mu.Lock()
	defer b.catalog.mu.Unlock()
	if _, ok := b.catalog.items[key]; !ok {
		return nil, expired
	}
	target, issue := b.store.PreviewImport(project, workspace, candidate)
	c.session, c.resumeTarget, c.previewed = candidate, target, issue == nil
	c.session.Details, c.session.Messages, c.session.Preview = nil, nil, ""
	b.catalog.items[key] = c
	result := data{"title": candidate.Title, "preview": candidate.Preview, "target": target}
	if len(candidate.Messages) > 0 {
		result["messages"] = candidate.Messages
	}
	if len(candidate.Details) > 0 {
		result["details"] = candidate.Details
	}
	if candidate.Truncated {
		result["truncated"] = true
	}
	if issue != nil {
		result["resumeIssue"] = issue.Error()
	}
	return result, nil
}

func (b *bridge) openHistory(project, workspace, key string) (data, error) {
	c, err := b.catalog.get(project, workspace, key, true)
	if err != nil {
		return nil, err
	}
	state := b.store.State()
	root, _, err := state.ResolveWorkspace(project, workspace)
	if err != nil {
		return nil, err
	}
	item, err := b.readChoice(c)
	if err != nil {
		return nil, err
	}
	// Some clients keep the same leaf ID when editing a message in place.
	if historyFingerprint(item) != c.fingerprint {
		return nil, errors.New("原会话有新内容或模型设置已变化，请刷新预览后再继续")
	}
	chat, err := b.store.ImportFromFolder(project, workspace, root, item, &c.resumeTarget)
	if err != nil {
		return nil, err
	}
	return data{"id": chat.ID}, nil
}
