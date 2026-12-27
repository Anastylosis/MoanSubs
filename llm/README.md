# moansubs for LLM agents

This directory teaches an AI assistant to work with moansubs: use the HTTP API
politely, run your own server, set up the Stash plugin or the Cove extension.

It holds one skill, [`skills/moansubs/`](skills/moansubs/SKILL.md), in the
[Agent Skills](https://agentskills.io) format: a `SKILL.md` file with a short header,
which Claude, OpenAI Codex, Grok Build and most open-source coding agents read.

The skill makes the assistant ask you before it publishes anything (an upload, scene details, a
vote, a request), sends full fingerprints or names from your library, or runs a server
command that changes accounts or data, such as `account purge`, `track withdraw`,
`release withdraw`, `import` and `stashbox backfill`. To run server commands it needs a
shell on the server's machine.

moansubs has no MCP server. To let an AI app find subtitles for your files, use
[MoanDrop](https://github.com/Anastylosis/MoanDrop), which has one and a skill of its
own.

## Installing the skill

Run these in a copy of this repository, and start a new session afterwards.

| Assistant | Command |
|---|---|
| Claude Code | `mkdir -p ~/.claude/skills && cp -r llm/skills/moansubs ~/.claude/skills/` |
| OpenAI Codex | `mkdir -p ~/.agents/skills && cp -r llm/skills/moansubs ~/.agents/skills/` |
| Grok Build | `mkdir -p ~/.grok/skills && cp -r llm/skills/moansubs ~/.grok/skills/` |
| OpenCode | nothing more if it is installed for Claude Code or Codex, since it reads both folders; else `mkdir -p ~/.config/opencode/skills && cp -r llm/skills/moansubs ~/.config/opencode/skills/` |

Other agents that read `SKILL.md` folders take the same folder in their own place. For
one project only, use `.claude/skills` or `.agents/skills` inside it. The assistant
picks the skill up when you ask about its subject. To call it by name, type
`/moansubs` in Claude Code and Grok Build, or `$moansubs` in Codex.

**Claude desktop and claude.ai.** Zip the folder
(`cd llm/skills && zip -r moansubs.zip moansubs`) and upload it under Customize → Skills.
There it cannot reach a server on your own network or run its commands, but it can
help with configuration, API clients and the plugin.

## Local models

For a model without an agent around it (Ollama, llama.cpp, vLLM, LM Studio), use the body
of [`SKILL.md`](skills/moansubs/SKILL.md), everything below the second `---`, as the
system prompt. There is no tool definition here: the skill is about HTTP requests and
a server's administration, so give the model your own tool for HTTP requests. Let
it make `GET` requests freely and confirm the others with the person. Do not give a small
model a shell on the server.

A test (`TestLLMDocs`) fails when something named in this directory stops existing.
