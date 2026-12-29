# FewPeers

**English** · [简体中文](README.zh-CN.md)

FewPeers is a **personal desktop workspace for multiple AI assistants**. It brings Codex, Antigravity, Cursor, Grok, Pi and a built-in assistant into one application, with **conversations, working folders and tasks** organized by project.

FewPeers displays independent answers side by side for review. Selected passages can be handed off to another assistant, and supported sessions from other apps can resume in the same workspace. Its built-in assistant can search project files, draft documents and save changes to the workspace with permission.

[Collaboration](#multiple-ai-assistants) · [Handoffs](#task-handoffs) · [History](#conversation-history) · [Projects](#projects-and-tasks) · [Connections](#assistants-and-accounts) · [Files](#files-and-permissions) · [Usage](#usage-and-performance) · [Quick start](#quick-start) · [Guide in Chinese](docs/FewPeers-Quickstart.pdf)

## Multiple AI assistants

Several assistants can answer the same question **in parallel**. Each receives the same attachments and works independently. FewPeers displays their answers side by side and keeps each assistant’s history separate through follow-up questions.

An **independent review** checks one answer or compares several against the original question and materials. Reviews can be scheduled before sending the question or requested after the answers arrive. Each reviewer works without seeing other reviewers’ comments.

*Screenshots show the Chinese interface with simulated projects, accounts, model labels, responses and usage data.*

![Answers from Codex and Antigravity side by side with an independent review from Pi below](images/answers.png)

## Task handoffs

An answer or review can become the starting point for a new task. The handoff editor controls which passages to include, which assistant takes over and what permissions it receives. **The new conversation links back to its source** without requiring the full transcript.

A conversation can also branch from a specific reply, preserving the original thread while another approach is explored.

![Handoff editor with the receiving assistant, permissions, selected text and next instruction](images/handoff.png)

## Conversation history

**⌘K** searches across projects, with filters for assistant platform and date. It searches titles and messages in FewPeers conversations and the session titles available from supported external clients.

After a preview, a supported session can resume in read-only mode once the account and session state are verified. Selected passages can also be quoted in a new conversation.

![A Codex session preview with text selected for a new conversation and an option to resume the original session](images/history.png)

## Projects and tasks

Projects keep conversations and tasks together with the folders they belong to. A project can have several workspaces, each linked to a local folder or an existing Git worktree. The sidebar groups conversations by project or workspace.

Tasks appear in a list or on a board with four stages, **To do, In progress, Awaiting confirmation and Done**. A linked task opens the conversation where the work was discussed.

![Project sidebar and four-column board with a link from an active task to its conversation](images/board.png)

## Assistants and accounts

Subscriptions and metered APIs can be used in the same workspace. Each assistant has its own set of enabled accounts and a default model. The model picker identifies the account and billing source.

| Connection | Supported options |
| --- | --- |
| Built-in assistant with an API key | DeepSeek, Zhipu GLM and Gemini |
| Existing subscriptions | ChatGPT through a signed-in Codex client or Google through a signed-in Antigravity client |
| External assistants | Codex, Antigravity, Cursor, Grok and Pi, each with its corresponding client installed |

Available models and features depend on the client and account. A failed subscription request does not automatically switch to a paid API. Pi uses its own billing configuration.

![Assistant settings with two subscriptions, a metered API and a preferred connection](images/agents.png)

## Files and permissions

Typing `@` in a conversation searches workspace files. Attachments can include PDFs, text and screenshots. With a direct API connection, the built-in assistant can search materials, use tools and prepare Markdown or plain-text documents for preview. Authorized changes can be saved to the workspace.

**Parallel answers and reviews are read-only.** Supported single-assistant tasks can write within the workspace under a selected approval policy. The smart approval setting allows new ordinary documents and asks for confirmation before overwriting existing files.

![Read-only mode, three workspace write policies and full access in the permissions menu](images/permission.png)

## Usage and performance

FewPeers counts **questions, answers, reviews and model requests** separately. A single question can trigger several requests. Filter activity in FewPeers by project, workspace, conversation, platform, account or model. Conversation details show token breakdowns, cache usage, time to first token and output speed.

Provider-reported charges and estimates based on token prices appear separately. When pricing data is incomplete, FewPeers shows how many assistant runs the estimate covers. A single run may involve several model requests. Provider bills determine actual charges.

![Usage dashboard with request counts, token breakdown, cost coverage, timing and per-conversation details](images/usage.png)

## Quick start

Version **0.3.0** is a macOS source preview with a Chinese interface. Support for additional desktop platforms is planned.

1. Build and launch the app using the instructions below. **体验协作示例** opens an offline walkthrough with prepared answers, a review and an editable handoff. It requires no account.
2. Add a connection under **设置 → 账号** (Settings → Accounts), enable the account under **Agent**, then set a default model under **模型**.
3. Start a conversation and select a project and workspace. A new conversation starts with one assistant. **加一位** adds another assistant and **加评审** schedules a review.
4. After the answers arrive, **邀请评审** requests a review. **接着做** opens the handoff editor, and **加入看板** creates a task after confirmation.

The [illustrated guide in Chinese (PDF)](docs/FewPeers-Quickstart.pdf) covers the controls. **Read-only access still allows data to be read and sent.** Reviewers receive the question, materials and complete candidate answers for that turn, including generated documents. Check recipients and workspace permissions before sharing files. FewPeers stores conversations and images in a local database without additional application-level encryption. See [Privacy](PRIVACY.md).

## Building on macOS

This preview targets macOS 13.3 or later and has been tested on Apple silicon. Building requires Xcode Command Line Tools, Go 1.25 or later, Node.js 22.18 or later and npm. Run the following commands in the source directory.

```sh
make app
open build/FewPeers.app
```

The first build downloads dependencies and Electron. The build targets the current Mac’s architecture and uses an ad hoc signature without Apple notarization.

## Source overview

- **Independent conversations.** The [composer](ui/composer.tsx) collects the question and participants. The [workbench service](internal/workbench/service.go) schedules individual jobs. In the [request builder](internal/workbench/context.go), `buildRequest` assembles each assistant’s own conversation history.
- **Review requests.** In the [review scheduler](internal/workbench/review.go), `prepareReviews` checks the candidate answers and reviewers. [`buildReview`](internal/workbench/context.go) combines the question, materials and complete answers in a separate request.
- **Handoff scope.** [`TransferDialog`](ui/collaboration.tsx) handles previews and edits. The [handoff tests](tests/chat-view.mjs) cover selected exchanges and full conversations.

Run `make test` from a graphical macOS session with Python 3 and Google Chrome. For Playwright Chromium, run `make ui` and `npx playwright install chromium` first. Run `make core-test` for Go tests and static checks alone.
