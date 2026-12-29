package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"fewpeers/internal/agent"
	"fewpeers/internal/workbench"
)

type installed interface {
	agent.Runner
	Available(string) bool
	ProbeIdentity(context.Context, string, string) (string, string, error)
	Folder(string, string) (string, error)
	List(context.Context, string, string) ([]agent.Session, bool, error)
	Read(context.Context, agent.Session, string) (agent.Session, error)
}

type bridge struct {
	projectHome string
	ctx         context.Context
	cancel      context.CancelFunc
	store       *workbench.Store
	service     *workbench.Service
	local       installed
	core        *agent.Engine
	keys        keyStore
	verified    bindingProbes
	approvals   sync.Map
	auth        authorization
	catalog     picker
	writer      *json.Encoder
	writeMu     sync.Mutex
	jobs        sync.WaitGroup
}

func newBridge(store *workbench.Store, local installed, out io.Writer) *bridge {
	ctx, cancel := context.WithCancel(context.Background())
	b := &bridge{store: store, local: local, ctx: ctx, cancel: cancel, writer: json.NewEncoder(out)}
	b.auth.extensions = enabledGrants(store.State().Extensions)
	b.core = agent.NewEngine(b.keys.get)
	b.keys.onChange = func(slot string, replacing bool) {
		b.auth.revoke(slot)
		// keyStore holds its write lock and has not published the new key.
		if replacing {
			b.core.InvalidateCatalog(slot)
		}
	}
	b.service = workbench.NewService(store, b, func(ev workbench.Event) {
		if ev.Reply != nil {
			scrub(ev.Reply)
		}
		b.write(response{Event: &ev})
	})
	return b
}

func (b *bridge) Run(ctx context.Context, q agent.Request, emit func(agent.Progress)) (agent.Result, error) {
	ctx = b.PinAuthorization(ctx)
	state := b.store.State()
	if !state.Linked(q.Target) || !state.HasAccount(q.Target) {
		return agent.Result{}, errors.New("此账号已移除或不属于当前服务。请重新选择账号。")
	}
	if err := b.AccountReady(ctx, q.Target); err != nil {
		return agent.Result{}, err
	}
	if _, err := b.EffectiveTarget(q.Target); err != nil {
		return agent.Result{}, err
	}
	q.ExtractPDF = extractPDF
	q.Approve = b.approver(q.ChatID, q.ReplyID)
	q.APIKey = ""
	q.Extensions = nil
	runner := agent.Runner(b.local)
	if q.Target.Platform() == "fewpeers" && agent.IsAPI(q.Target.Route) {
		runner = b.core
		extensions, err := b.requestExtensions(ctx, q, state.Extensions)
		if err != nil {
			return agent.Result{}, err
		}
		q.Extensions = extensions
	} else if agent.IsAPI(q.Target.Route) {
		q.APIKey = b.keys.get(q.Target.CredentialSlot())
		if q.APIKey == "" {
			return agent.Result{}, errors.New("所选账号密钥不可用，已停止发送")
		}
	}
	ctx, release, err := b.auth.watch(ctx, q.Target.CredentialSlot(), q.Extensions, linkSubject(q.Target))
	if err != nil {
		return agent.Result{}, err
	}
	defer release()
	var result agent.Result
	if q.Target.Executor == "fewpeers" {
		result, err = b.core.RunSubscription(ctx, q, runner, emit)
	} else {
		result, err = runner.Run(ctx, q, emit)
	}
	if context.Cause(ctx) == agent.ErrAuthorizationChanged {
		return result, agent.ErrAuthorizationChanged
	}
	return result, err
}
func (b *bridge) close() {
	b.cancel()
	b.jobs.Wait()
	b.service.Wait()
}

type call struct {
	ID     string          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}
type response struct {
	ID     string `json:"id,omitempty"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
	Event  any    `json:"event,omitempty"`
}

func (b *bridge) write(out response) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	if b.writer.Encode(out) != nil {
		b.cancel()
	}
}
func (b *bridge) serve(in io.Reader) {
	b.serveRequests(in, b.jobs.Go)
}

func (b *bridge) serveRequests(in io.Reader, startSubmission func(func())) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 32*1024), 14<<20)
	slots := make(chan struct{}, 6)
	// Image-capability checks may initialize several local clients. While a
	// send is being checked, continue to accept stops and approval answers.
	dispatch := make(chan struct{}, 6)
	for scanner.Scan() {
		var request call
		if json.Unmarshal(scanner.Bytes(), &request) != nil || len(request.ID) > 90 || request.ID == "" {
			b.write(response{Error: "无法识别请求"})
			continue
		}
		handle := func(ctx context.Context) {
			value, err := b.dispatchContext(ctx, request.Method, request.Params)
			if err != nil {
				b.write(response{ID: request.ID, Error: err.Error()})
				return
			}
			b.write(response{ID: request.ID, Result: value})
		}
		switch request.Method {
		case "chat.send", "chat.review", "chat.retry":
			select {
			case dispatch <- struct{}{}:
				// Capture the grant before the next pipe request can revoke it.
				ctx := b.store.PinWorkspace(b.PinAuthorization(b.ctx))
				startSubmission(func() {
					defer func() { <-dispatch }()
					handle(ctx)
				})
			default:
				b.write(response{ID: request.ID, Error: "正在核对其他对话，请稍后重试"})
			}
		case "history.list", "history.preview", "history.open", "connection.probe", "account.details", "account.validate", "models.list", "extension.probe", "files.read", "files.reference", "files.list":
			select {
			case slots <- struct{}{}:
				b.jobs.Go(func() { defer func() { <-slots }(); handle(b.ctx) })
			default:
				b.write(response{ID: request.ID, Error: "请稍等当前检查完成"})
			}
		default:
			handle(b.ctx)
		}
	}
	b.close()
}

type data = map[string]any

var errInput = errors.New("请检查输入内容")

func decode(payload json.RawMessage, dst any) error {
	if len(payload) == 0 || payload[0] != '{' || json.Unmarshal(payload, dst) != nil {
		return errInput
	}
	return nil
}
func (b *bridge) dispatch(method string, raw json.RawMessage) (any, error) {
	return b.dispatchContext(b.ctx, method, raw)
}

func (b *bridge) dispatchContext(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	var args struct {
		ExpectedLocation                                                             *workbench.ExpectedLocation
		ID, ChatID, ReplyID, Title, Action, Route, ProjectID, WorkspaceID, Key, Name string
		Days                                                                         int
		Remembered, MakeDefault                                                      bool
		Target                                                                       agent.Target
		ProbeID                                                                      string
	}
	if err := decode(raw, &args); err != nil {
		return nil, err
	}
	ok := data{"ok": true}
	switch method {
	case "snapshot":
		return b.snapshot(), nil
	case "pictures.validate":
		var picture struct{ Image string }
		if err := decode(raw, &picture); err != nil {
			return nil, err
		}
		_, err := agent.Picture(picture.Image)
		return ok, err
	case "pictures.read":
		return b.store.ReadPicture(args.ID)
	case "agents.save":
		var links struct {
			Platform string
			Accounts []string
			Reset    bool
		}
		if err := decode(raw, &links); err != nil {
			return nil, err
		}
		return ok, b.saveAgentLinks(links.Platform, links.Accounts, links.Reset)
	case "account.details":
		return b.accountDetails(args.ProjectID, args.WorkspaceID, args.Target)
	case "account.validate":
		// An unsaved credential must not displace an existing named or legacy slot.
		var temporary keyStore
		if args.Key == "" {
			return nil, errInput
		}
		if err := temporary.set(args.Route, "", args.Key, false); err != nil {
			return nil, err
		}
		return agent.NewEngine(temporary.get).Catalog(b.ctx, agent.Target{Route: args.Route})
	case "key.set":
		return ok, b.setKey(raw)
	case "target.save":
		return ok, b.saveTarget(args.Target, args.Name, args.MakeDefault, args.ProjectID, args.WorkspaceID, args.ProbeID)
	case "account.remove":
		return ok, b.removeAccount(args.Target)
	case "connection.probe":
		return b.probe(args.ProjectID, args.WorkspaceID, args.Route)
	case "project.select":
		return ok, b.store.SelectProject(args.ProjectID)
	case "project.save":
		var item workbench.Project
		if err := decode(raw, &item); err != nil {
			return nil, err
		}
		if b.projectHome != "" {
			return b.store.SaveDesktopProject(item, b.projectHome)
		}
		return b.store.SaveProject(item)
	case "card.move":
		var move struct{ ID, Stage string }
		if err := decode(raw, &move); err != nil {
			return nil, err
		}
		return b.store.MoveCard(move.ID, move.Stage)
	case "card.save":
		var item struct {
			workbench.Card
			Previous *workbench.Card `json:"previous"`
		}
		if err := decode(raw, &item); err != nil {
			return nil, err
		}
		return b.store.SaveCardEdit(item.Card, item.Previous)
	case "card.delete":
		return ok, b.store.DeleteCard(args.ID)
	case "chat.edit":
		return ok, b.store.EditChat(args.ID, args.Action, args.Title)
	case "chat.send":
		var item workbench.Send
		if err := decode(raw, &item); err != nil {
			return nil, err
		}
		id, err := b.service.Start(ctx, item)
		return data{"id": id}, err
	case "chat.review":
		var item workbench.Review
		if err := decode(raw, &item); err != nil {
			return nil, err
		}
		if len(item.ExpectedReplies) == 0 {
			return nil, errInput
		}
		return ok, b.service.Judge(ctx, item)
	case "chat.savePending":
		return ok, b.service.SavePending(args.ChatID, args.ReplyID)
	case "chat.retry":
		return ok, b.service.RetryAt(ctx, args.ChatID, args.ReplyID, args.ExpectedLocation)
	case "chat.stop":
		return data{"stopped": b.service.Stop(args.ChatID)}, nil
	case "history.list":
		return b.list(args.ProjectID, args.WorkspaceID, args.Route, args.Days)
	case "history.preview":
		return b.preview(args.ProjectID, args.WorkspaceID, args.Key)
	case "history.open":
		return b.openHistory(args.ProjectID, args.WorkspaceID, args.Key)
	default:
		return b.workspaceAction(method, raw)
	}
}

func (b *bridge) withFolder(projectID string, fn func(context.Context, string) error) error {
	return b.withWorkspace(projectID, "", fn)
}
func (b *bridge) withWorkspace(projectID, workspace string, fn func(context.Context, string) error) error {
	return b.withWorkspaceContext(b.ctx, projectID, workspace, fn)
}
func (b *bridge) withWorkspaceContext(parent context.Context, projectID, workspace string, fn func(context.Context, string) error) error {
	st := b.store.State()
	root, _, err := st.ResolveWorkspace(projectID, workspace)
	if err != nil {
		return err
	}
	folder, err := b.local.Folder(projectID, root)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 35*time.Second)
	defer cancel()
	return fn(ctx, folder)
}
