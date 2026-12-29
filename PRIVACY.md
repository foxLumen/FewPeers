# Privacy · 隐私说明

[English overview](README.md) · [中文项目介绍](README.zh-CN.md)

## Local storage

The macOS preview stores conversations, images, document drafts, file references, paths, tasks and usage in `~/Library/Application Support/FewPeers/workspace.sqlite`. The database has no additional application-level encryption. Model listings and reference prices use separate local storage. API keys can stay in memory or be saved to macOS Keychain. External clients manage their own credentials and history.

## Data shared with services and clients

- Live requests send the prompt and relevant context to the selected service or client. Account checks and model discovery can contact providers before you send a prompt.
- Reviewers receive the question, materials, instructions and full candidate answers. A handoff starts a new conversation with the content you confirm. Inspect quoted text and attachments before sending.
- Ordinary direct API requests can include enabled skill instructions. File access can supply additional content. Local tools and remote MCP servers can receive arguments and return data to the model. Use only trusted tools and grant the smallest scope you need.
- Stopping a request cannot recall data already sent or undo completed actions. Removing local records leaves project files and copies held by other apps or services in place.

For a public bug report, use a fresh example. Leave out account details, keys, logs, local paths, private conversations and workspace databases. Inspect screenshots and archives before attaching them.

## 本机保存什么

macOS 预览版将对话、图片、文档草稿、资料引用、路径、任务和用量保存在 `~/Library/Application Support/FewPeers/workspace.sqlite`。应用未对数据库额外加密。型号目录和参考单价使用独立的本地存储。API 密钥可暂存在内存中或保存到 macOS 钥匙串。外部客户端自行管理凭据和历史。

## 哪些信息可能发送出去

- 真实请求会把问题和相关上下文交给选中的服务或客户端。发送问题之前，账号检查和型号查询也可能联系提供商。
- 评审会收到问题、材料、要求和完整候选答案。接力会带着你确认的内容新开对话。发送前请检查引用和附件。
- 普通直连 API 请求可能包含已启用的技能说明。文件读取可能提供更多内容。本机工具或远程 MCP 服务可以收到调用参数，结果可能返回给模型。仅使用可信工具，并按需授权。
- 停止请求无法撤回已发送的数据或撤销已完成的操作。移除本机记录后，项目文件、其他应用和服务端的副本仍可能保留。

公开反馈问题时，请用新建的示例复现。不要附上账号、密钥、日志、本机路径、私人对话或工作台数据库。上传前逐一检查截图和压缩包。
