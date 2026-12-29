package workbench

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"fewpeers/internal/agent"
)

// ExpectedLocation pins the roots shown when the user chose recipients.
// This is a precondition only. The store always supplies the actual paths.
type ExpectedLocation struct {
	ProjectID   string   `json:"projectID"`
	WorkspaceID string   `json:"workspaceID"`
	Folder      string   `json:"folder"`
	Related     []string `json:"related"`
}

func (expected *ExpectedLocation) matches(q agent.Request) bool {
	return expected == nil || (expected.ProjectID == q.ProjectID && expected.WorkspaceID == q.WorkspaceID &&
		expected.Folder == q.Folder && slices.Equal(expected.Related, q.Related))
}

type Send struct {
	ExpectedLocation *ExpectedLocation `json:"expectedLocation,omitempty"`
	WorkspaceID      string            `json:"workspaceID,omitempty"`
	Permission       string            `json:"permission,omitempty"`
	FullConfirmed    bool              `json:"fullConfirmed,omitempty"`
	ProjectID        string            `json:"projectID"`
	ChatID           string            `json:"chatID,omitempty"`
	CardID           string            `json:"cardID,omitempty"`
	SourceID         string            `json:"sourceID,omitempty"`
	Prompt           string            `json:"prompt"`
	Context          string            `json:"context,omitempty"`
	Files            []agent.Material  `json:"files,omitempty"`
	Targets          []agent.Target    `json:"targets"`
	Review           *ReviewPlan       `json:"review,omitempty"`
}
type ReviewPlan struct {
	More     []agent.Target `json:"more,omitempty"`
	Target   agent.Target   `json:"target"`
	Criteria string         `json:"criteria"`
}
type Review struct {
	SelfConfirmed    bool              `json:"selfConfirmed,omitempty"`
	RetryReplyID     string            `json:"retryReplyID,omitempty"`
	ReassignFrom     string            `json:"reassignFrom,omitempty"`
	ExpectedReplies  []string          `json:"expectedReplies"`
	ExpectedLocation *ExpectedLocation `json:"expectedLocation,omitempty"`
	More             []agent.Target    `json:"more,omitempty"`
	ChatID           string            `json:"chatID"`
	TurnID           string            `json:"turnID"`
	Target           agent.Target      `json:"target"`
	Criteria         string            `json:"criteria"`
}

type Event struct {
	Kind   string `json:"kind"`
	ChatID string `json:"chatID"`
	Reply  *Reply `json:"reply,omitempty"`
	Error  string `json:"error,omitempty"`
}

type Service struct {
	store     *Store
	runner    agent.Runner
	notify    func(Event)
	mu        sync.Mutex
	jobs      map[string]context.CancelFunc
	preparing map[string]bool
	pending   map[string]pendingReply
	wg        sync.WaitGroup
}

func NewService(store *Store, runner agent.Runner, notify func(Event)) *Service {
	if notify == nil {
		notify = func(Event) {}
	}
	return &Service{store: store, runner: runner, notify: notify, jobs: make(map[string]context.CancelFunc), preparing: make(map[string]bool), pending: make(map[string]pendingReply)}
}

type job struct {
	request agent.Request
	reply   Reply
}

func newReply(target agent.Target) Reply {
	return Reply{ID: newID(), At: timestamp(), Target: target, Status: "running"}
}

func makeJob(chat *Chat, reply Reply, request agent.Request, related []string) job {
	request.ChatID, request.ReplyID = chat.ID, reply.ID
	request.ProjectID, request.WorkspaceID = chat.ProjectID, chat.WorkspaceID
	request.Permission = request.Access()
	request.Related = related
	return job{request, reply}
}

var (
	errBusy            = errors.New("这段对话还在生成中，请先停止或等它完成")
	errLegacyLogin     = errors.New("旧记录未保存原账号，无法核对这次发送的接收者。请引用所需内容到新对话。")
	errUnverifiedLogin = errors.New("无法核对所选本机账号，请重新选择当前登录后再发送")
)

type authorizationGuard interface {
	PinAuthorization(context.Context) context.Context
	AccountReady(context.Context, agent.Target) error
}

type selectionGuard interface {
	EffectiveTarget(agent.Target) (agent.Target, error)
}

type loginVerifier interface {
	CurrentLogin(ctx context.Context, target agent.Target, projectID, folder string) (string, error)
}

func (s *Service) pinAuthorization(ctx context.Context) context.Context {
	ctx = s.store.PinWorkspace(ctx)
	if guard, ok := s.runner.(authorizationGuard); ok {
		return guard.PinAuthorization(ctx)
	}
	return ctx
}

func (s *Service) checkSelection(jobs []job, invitation *ReviewPlan) error {
	guard, ok := s.runner.(selectionGuard)
	group := make([]agent.Target, 0, len(jobs))
	for _, j := range jobs {
		group = append(group, j.request.Target)
	}
	if invitation != nil {
		group = append(group, invitation.targets()...)
	}
	for i, t := range group {
		if needsVerifiedLogin(t) {
			return errUnverifiedLogin
		}
		if !ok {
			continue
		}
		effective, err := guard.EffectiveTarget(t)
		if err != nil {
			return err
		}
		group[i] = effective
	}
	if !ok {
		return nil
	}
	return checkTeam(group)
}

func (s *Service) checkAccount(ctx context.Context, st *State, t agent.Target) error {
	if !st.Linked(t) {
		return errors.New("这个 Agent 未启用所选账号，请在设置的 Agent 页面重新选择")
	}
	if !st.HasAccount(t) {
		return errors.New("账号已移除，请重新选择账号")
	}
	if guard, ok := s.runner.(authorizationGuard); ok {
		return guard.AccountReady(ctx, t)
	}
	return nil
}

// Only a new question without imported context can resolve an unpinned
// selection. A stored recipient is immutable, including when a retry has no
// native thread. Probes receive no question or files and run outside the locks.
func (s *Service) verifyInitialTargets(ctx context.Context, in *Send) error {
	if in.ChatID != "" || in.SourceID != "" || in.Context != "" {
		return nil
	}
	targets := slices.Clone(in.Targets)
	if in.Review != nil {
		targets = append(targets, in.Review.targets()...)
	}
	if !slices.ContainsFunc(targets, needsVerifiedLogin) {
		return nil
	}
	verifier, ok := s.runner.(loginVerifier)
	if !ok {
		return errUnverifiedLogin
	}

	st := s.store.State()
	folder, related, err := st.resolveWorkspace(in.ProjectID, in.WorkspaceID)
	if err != nil {
		return err
	}
	location := ExpectedLocation{ProjectID: in.ProjectID, WorkspaceID: in.WorkspaceID, Folder: folder, Related: related}
	request := agent.Request{ProjectID: location.ProjectID, WorkspaceID: location.WorkspaceID, Folder: folder, Related: related}
	if !in.ExpectedLocation.matches(request) {
		return errors.New("工作目录已变化，请核对后重新发送。")
	}
	logins := make(map[string]string)
	for i, t := range targets {
		if !needsVerifiedLogin(t) {
			continue
		}
		if err := s.checkAccount(ctx, &st, t); err != nil {
			return err
		}
		id := logins[t.Route]
		if id == "" {
			id, err = verifier.CurrentLogin(ctx, t, in.ProjectID, folder)
			if err != nil {
				return err
			}
			if !agent.ValidAccountID(id) {
				return errUnverifiedLogin
			}
			logins[t.Route] = id
		}
		targets[i].LoginID = id
	}
	if err := checkTeam(targets); err != nil {
		return err
	}
	in.ExpectedLocation = &location
	if in.Review != nil {
		in.Review.Target = targets[len(in.Targets)]
		in.Review.More = targets[len(in.Targets)+1:]
	}
	in.Targets = targets[:len(in.Targets)]
	return nil
}

func (s *Service) Start(ctx context.Context, in Send) (string, error) {
	if strings.TrimSpace(in.Prompt) == "" && agent.HasImages(in.Files) {
		in.Prompt = "请分析图片中的内容。"
	}
	if err := checkSend(in); err != nil {
		return "", err
	}
	id := in.ChatID
	if id == "" {
		id = newID()
	}
	// Neither a later draft edit nor a changed on-disk invitation may
	// redirect a live answer to a different reviewer.
	if in.Review != nil {
		plan := *in.Review
		plan.More = slices.Clone(plan.More)
		plan.Criteria = strings.TrimSpace(plan.Criteria)
		in.Review = &plan
	}
	ctx = s.pinAuthorization(ctx)
	if err := s.verifyInitialTargets(ctx, &in); err != nil {
		return "", err
	}
	err := s.schedule(ctx, id, in.Review, in.ExpectedLocation, func(st *State) ([]job, error) {
		folder, related, err := st.resolveWorkspace(in.ProjectID, in.WorkspaceID)
		if err != nil {
			return nil, err
		}
		answerLimit, reviewLimit := st.limits()
		if len(in.Targets) > answerLimit {
			return nil, errors.New("回答人数超过当前上限，请在设置中调整")
		}
		if in.CardID != "" {
			// Link exactly once in the same transaction that creates the chat.
			i := slices.IndexFunc(st.Cards, func(c Card) bool {
				return c.ID == in.CardID && c.ProjectID == in.ProjectID && c.WorkspaceID == in.WorkspaceID && c.ChatID == ""
			})
			if i < 0 || in.ChatID != "" || in.SourceID != "" {
				return nil, errors.New("无法关联任务，请回到当前项目的看板检查")
			}
			st.Cards[i].ChatID = id
			st.Cards[i].Updated = timestamp()
		}
		if in.SourceID != "" {
			source := st.chat(in.SourceID)
			if source == nil || source.ProjectID != in.ProjectID {
				return nil, errors.New("无法引用其他项目或已删除的对话")
			}
		}
		if in.ChatID == "" {
			words := []rune(strings.Join(strings.Fields(in.Prompt), " "))
			title := string(words[:min(42, len(words))])
			st.Chats = append(st.Chats, Chat{ID: id, Title: title, ProjectID: in.ProjectID, WorkspaceID: in.WorkspaceID, SourceID: in.SourceID})
		}
		chat := st.chat(id)
		if chat == nil || chat.Archived || chat.ProjectID != in.ProjectID || chat.WorkspaceID != in.WorkspaceID {
			return nil, errors.New("对话已归档或不属于当前工作区")
		}
		if chat.running() {
			return nil, errBusy
		}
		if n := len(chat.Turns); n > 0 {
			previous := chat.Turns[n-1].Replies
			for _, r := range previous {
				if needsVerifiedLogin(r.Target) {
					return nil, errLegacyLogin
				}
			}
			if !sameTeam(previous, in.Targets) {
				return nil, errors.New("当前对话保留了原有回答者。请使用交接来更换 AI。")
			}
		}
		access := agent.Request{Permission: in.Permission, Parallel: len(in.Targets) > 1}
		turn := Turn{ID: newID(), Prompt: strings.TrimSpace(in.Prompt), Files: slices.Clone(in.Files), Context: in.Context, At: timestamp(), Permission: access.Access()}
		if err := s.store.checkNewPicks(chat, turn.Files); err != nil {
			return nil, err
		}
		if plan := in.Review; plan != nil {
			targets := plan.targets()
			if len(targets) > reviewLimit {
				return nil, errReviewLimit
			}
			turn.RequestedJudge, turn.ExtraRequested = &targets[0], targets[1:]
			turn.Criteria = plan.Criteria
		}
		for _, target := range in.Targets {
			turn.Replies = append(turn.Replies, newReply(target))
		}
		chat.Updated = turn.At
		chat.Turns = append(chat.Turns, turn)
		jobs := make([]job, 0, len(turn.Replies))
		for _, r := range turn.Replies {
			req, err := buildRequest(chat, len(chat.Turns)-1, r, folder)
			if err != nil {
				return nil, err
			}
			jobs = append(jobs, makeJob(chat, r, req, related))
		}
		return jobs, nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Service) Judge(ctx context.Context, in Review) error {
	return s.schedule(s.pinAuthorization(ctx), in.ChatID, nil, in.ExpectedLocation, func(st *State) ([]job, error) {
		c := st.chat(in.ChatID)
		if c == nil {
			return nil, errors.New("找不到待评审对话")
		}
		if c.running() {
			return nil, errBusy
		}
		for i := range c.Turns {
			t := &c.Turns[i]
			if t.ID != in.TurnID {
				continue
			}
			return s.prepareReviews(st, c, t, ReviewPlan{Target: in.Target, More: in.More, Criteria: in.Criteria}, &in)
		}
		return nil, errors.New("找不到待评审的问题")
	})
}

func (s *Service) Retry(ctx context.Context, chatID, replyID string) error {
	return s.RetryAt(ctx, chatID, replyID, nil)
}

func (s *Service) RetryAt(ctx context.Context, chatID, replyID string, expected *ExpectedLocation) error {
	return s.schedule(s.pinAuthorization(ctx), chatID, nil, expected, func(st *State) ([]job, error) {
		chat := st.chat(chatID)
		if chat == nil || chat.Archived || len(chat.Turns) == 0 {
			return nil, errors.New("没有可重试的问题")
		}
		if chat.running() {
			return nil, errBusy
		}
		for i := range chat.Turns {
			turn := &chat.Turns[i]
			for _, reviewer := range turn.judges() {
				if reviewer.ID == replyID && reviewer.Status != "done" {
					if needsVerifiedLogin(reviewer.Target) {
						return nil, errLegacyLogin
					}
					return nil, errReviewConfirmation
				}
			}
		}
		i := len(chat.Turns) - 1
		last := &chat.Turns[i]
		for _, reviewer := range last.judges() {
			if reviewer.Status == "done" {
				return nil, errors.New("已有评审，请另开对话以保留原始依据")
			}
		}
		for j, reply := range last.Replies {
			if reply.ID != replyID || reply.Status == "done" {
				continue
			}
			if needsVerifiedLogin(reply.Target) {
				return nil, errLegacyLogin
			}
			folder, related, err := st.resolveWorkspace(chat.ProjectID, chat.WorkspaceID)
			if err != nil {
				return nil, err
			}
			fresh := newReply(reply.Target)
			req, err := buildRequest(chat, i, fresh, folder)
			if err != nil {
				return nil, err
			}
			// Retrying an incomplete response never grants a second write.
			req.Permission = "readonly"
			fresh.Backup = last.beforeRetry(&reply, false)
			last.Replies[j] = fresh
			chat.Updated = timestamp()
			return []job{makeJob(chat, fresh, req, related)}, nil
		}
		return nil, errors.New("仅可单独重试最后一轮未完成的回答")
	})
}

func (s *Service) schedule(parent context.Context, id string, invitation *ReviewPlan, expected *ExpectedLocation, prepare func(*State) ([]job, error)) error {
	// Don't let a retry, second submission or other review replace the
	// user's candidates while the capability check runs outside store locks.
	s.mu.Lock()
	if s.preparing[id] {
		s.mu.Unlock()
		return errBusy
	}
	s.preparing[id] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.preparing, id)
		s.mu.Unlock()
	}()
	return s.withImageCheck(parent, func(batch *imageBatch) error {
		return s.enqueue(parent, id, invitation, expected, prepare, batch)
	})
}

func (s *Service) enqueue(parent context.Context, id string, invitation *ReviewPlan, expected *ExpectedLocation, prepare func(*State) ([]job, error), batch *imageBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := parent.Err(); err != nil {
		return err
	}
	for _, pending := range s.pending {
		if pending.chatID == id {
			return errors.New("请先重新保存这段对话中未保存的回复")
		}
	}
	if _, busy := s.jobs[id]; busy {
		return errBusy
	}
	if len(s.jobs) >= 6 {
		return errors.New("当前正在处理的对话较多，请稍等片刻")
	}
	var jobs []job
	err := s.store.change(func(st *State) error {
		var err error
		jobs, err = prepare(st)
		if err != nil {
			return err
		}
		if err := s.store.checkWorkspace(parent, jobs[0].request); err != nil {
			return err
		}
		if err := s.store.prepareMaterials(jobs); err != nil {
			return err
		}
		for _, j := range jobs {
			if !expected.matches(j.request) {
				return errors.New("工作目录已变化，请核对后重新发送。")
			}
		}
		if err := s.checkSelection(jobs, invitation); err != nil {
			return err
		}

		// Aborting the transaction keeps the previous partial reply and its
		// documents intact, including when a single team member is missing.
		if invitation != nil {
			for _, target := range invitation.targets() {
				if err := s.checkAccount(parent, st, target); err != nil {
					return err
				}
			}
		}
		for _, j := range jobs {
			if err := s.checkAccount(parent, st, j.request.Target); err != nil {
				return err
			}
		}
		return batch.check(jobs, invitation)
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Minute)
	s.jobs[id] = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if s.runBatch(ctx, id, jobs) && invitation != nil && ctx.Err() == nil {
			s.reviewAfterBatch(ctx, jobs[0].request, *invitation)
		}
		s.mu.Lock()
		delete(s.jobs, id)
		cancel()
		s.mu.Unlock()
		s.notify(Event{Kind: "changed", ChatID: id})
	}()
	return nil
}

func (s *Service) runBatch(ctx context.Context, id string, jobs []job) bool {
	var batch sync.WaitGroup
	completed := make([]bool, len(jobs))
	for i, j := range jobs {
		batch.Go(func() { completed[i] = s.execute(ctx, id, j) })
	}
	batch.Wait()
	return !slices.Contains(completed, false)
}

func (s *Service) execute(parent context.Context, id string, j job) bool {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	reply := j.reply
	var output strings.Builder
	started := time.Now()
	lastNotify, lastSave := time.Time{}, started
	overflow := false
	publish := func() {
		snapshot := visibleReply(reply)
		s.notify(Event{Kind: "reply", ChatID: id, Reply: &snapshot})
		lastNotify = time.Now()
	}
	update := func(ev agent.Progress) {
		if ctx.Err() != nil {
			return
		}
		if output.Len()+len(ev.Delta) > 480000 {
			overflow = true
			cancel()
			return
		}
		firstVisible := reply.Metrics.FirstTokenMS == 0 && (ev.Document != nil || strings.TrimSpace(ev.Delta) != "")
		if firstVisible {
			reply.Metrics.FirstTokenMS = max(1, time.Since(started).Milliseconds())
		}
		if ev.Action != "" && len(reply.Actions) < 64 {
			reply.Actions = append(reply.Actions, ev.Action)
		}
		if ev.Document != nil {
			if len(reply.Documents) >= 4 || ev.Document.Reference() || agent.CheckFiles(append(slices.Clone(reply.Documents), *ev.Document)) != nil {
				overflow = true
				cancel()
				return
			}
			reply.Documents = append(reply.Documents, *ev.Document)
		}
		output.WriteString(ev.Delta)
		reply.Text = output.String()
		if time.Since(lastNotify) >= 45*time.Millisecond || ev.Action != "" || ev.Document != nil {
			publish()
		}
		// A stalled stream may never call update again after its first text.
		if firstVisible || ev.Document != nil || time.Since(lastSave) >= 2*time.Second {
			if !s.persist(id, &reply) {
				cancel()
			}
			lastSave = time.Now()
		}
	}
	var result agent.Result
	err := ctx.Err()
	if err == nil {
		// Do not expose another runner's materials or authorization roots.
		j.request.Files = slices.Clone(j.request.Files)
		j.request.Related = slices.Clone(j.request.Related)
		result, err = s.runner.Run(ctx, j.request, update)
		// Only a visible reply counts as a first token. A tool action or a
		// failed connection can still have a duration and billable usage.
		result.Metrics.FirstTokenMS = reply.Metrics.FirstTokenMS
		result.Metrics.DurationMS = max(1, time.Since(started).Milliseconds())
	}
	reply.Metrics = result.Metrics
	reply.InputTokens, reply.OutputTokens = result.InputTokens, result.OutputTokens
	reply.ModelUsed = result.Model
	switch {
	case overflow:
		reply.Status = "failed"
		reply.Error = "超出单次回答限制，已停止接收"
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		reply.Status = "failed"
		reply.Error = "本次等待超时，已保留收到的内容"
	case ctx.Err() != nil || errors.Is(err, context.Canceled):
		reply.Status = "stopped"
		reply.Error = "已停止"
	case err != nil:
		reply.Status = "failed"
		reply.Error = err.Error()
	case strings.TrimSpace(reply.Text) == "" && len(reply.Documents) == 0:
		reply.Status = "failed"
		reply.Error = "没有收到可显示的回复"
	default:
		reply.Status = "done"
		if !agent.IsAPI(reply.Target.Route) && result.NativeID != "" && result.NativeVersion != "" {
			reply.NativeID = result.NativeID
			reply.NativeVersion = result.NativeVersion
			reply.NativeModel = result.NativeModel
		}
	}
	if !s.persist(id, &reply) {
		s.mu.Lock()
		s.pending[reply.ID] = pendingReply{chatID: id, terminal: reply}
		s.mu.Unlock()
		reply = notSaved(reply)
		s.notify(Event{Kind: "error", ChatID: id, Error: "有一条回复未保存，请先复制内容并检查可用空间。"})
	}
	publish()
	return reply.Status == "done"
}

func (s *Service) persist(chatID string, reply *Reply) bool {
	write := func(st *State) error {
		if c := st.chat(chatID); c != nil {
			for i := len(c.Turns) - 1; i >= 0; i-- {
				for _, r := range c.Turns[i].replies() {
					if r.ID == reply.ID {
						next := *reply
						turn := &c.Turns[i]
						turn.settleReply(&next, turn.isJudge(r))
						*r = next
						c.Updated = timestamp()
						return nil
					}
				}
			}
		}
		return errors.New("未找到原对话")
	}
	err := s.store.change(write)
	if errors.Is(err, errNativeBinding) {
		// Keep the answer, but never follow an ambiguous ID or trigger a review.
		reply.NativeID, reply.NativeVersion, reply.NativeModel = "", "", ""
		reply.Status = "failed"
		reply.Error = "未能核对原会话归属，已停止接续。请确认内容后另开对话。"
		err = s.store.change(write)
	}
	if err == nil {
		reply.settleBackup(nil)
	}
	return err == nil
}

func (s *Service) Stop(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cancel, ok := s.jobs[id]; ok {
		cancel()
		return true
	}
	return false
}

// Wait is called after dispatch stops. It does not itself cancel the parent context.
func (s *Service) Wait() { s.wg.Wait() }
