# smoke

[![Go package documentation](https://pkg.go.dev/badge/github.com/cneill/smoke)](https://pkg.go.dev/github.com/cneill/smoke)

## About

Smoke is my attempt at an agentic coding assistant for Go. It is tailored to *my* needs. Read more about why I built it
[here](https://techiavellian.com/introducing-smoke/).

The [raink](https://github.com/noperator/raink/) tool described in 
[this blog post](https://bishopfox.com/blog/raink-llms-document-ranking) was the direct inspiration for my `/rank`
command. My implementation is incomplete, but I still find it useful.

If people discover this repo and want to use it, I might write a more helpful README in the future. The code is quite
messy in some places, documentation is sparse to nonexistent, and there are likely many bugs. Caveat emptor.

## Motivation

* Pure hubris

## CLI Usage

`smoke [flags] [project path]`

```
GLOBAL OPTIONS:
   --help, -h     show help
   --version, -v  print the version

   LLM Configuration

   --effort string, -e string     The effort used for 'thinking'. Varies by provider. [$SMOKE_EFFORT]
   --max-tokens int, -t int       The max tokens to return in any given response (default: 16384) [$SMOKE_MAX_TOKENS]
   --model string, -m string      The provider's model to use, or an alias for it [$SMOKE_MODEL]
   --no-stream, -S                Disable streamed responses [$SMOKE_NO_STREAM]
   --provider string, -p string   One of the following: chatgpt, claude, gemini, grok, ollama [$SMOKE_PROVIDER]
   --temperature float, -T float  The temperature value to use with the model (default: 1) [$SMOKE_TEMPERATURE]

   Local Configuration

   --debug, -D              Enable debug logging. [$SMOKE_DEBUG]
   --no-git                 Disable the check for a git repository in the project path, and the use of repo root as the project path when within a git repository [$SMOKE_NO_GIT]
   --session NAME, -s NAME  The NAME of the session, which will be used to derive the log file and plan file names (default: "session") [$SMOKE_SESSION]

   One-shot

   --max-turns int  Max tool-call rounds when running a one-shot prompt from stdin (default: 50) [$SMOKE_MAX_TURNS]

   Providers

   --anthropic-api-key string  The API key for Anthropic. Required when provider is "claude" [$ANTHROPIC_API_KEY]
   --google-api-key string     The API key for Google. Required when provider is "gemini" [$GOOGLE_API_KEY]
   --ollama-host string        The base URL for the Ollama API. Used when provider is "ollama" (default: "http://localhost:11434/v1") [$OLLAMA_HOST]
   --openai-api-key string     The API key for OpenAI. Required when provider is "chatgpt" [$OPENAI_API_KEY]
   --xai-api-key string        The API key for xAI. Required when provider is "grok" [$XAI_API_KEY]
```

### Example invocation

```bash
smoke -p gemini -m neon ~/projects/example
```

### Example config file

Smoke will create a default config file in `~/.config/smoke/config.json` if one does not already exist. Right now it's
only useful for configuring MCP servers. The default config includes support for the [`gopls` MCP server][gopls_server]
out of the box.


```json
{
    "mcp": {
        "servers": [
            {
                "name": "example",
                "command": "example_tool",
                "args": [
                    "arg1",
                    "arg2"
                ],
                "enabled": false,
                "allowed_tools": [],
                "denied_tools": [
                    "dangerous_*",
                    "evil_tool"
                ],
                "plan_tools": [],
                "env": [
                    {
                        "var": "EXAMPLE_ENV_VAR",
                        "value": "EXAMPLE VALUE"
                    }
                ]
            },
            {
                "name": "gopls",
                "command": "gopls",
                "args": [
                    "mcp"
                ],
                "enabled": true,
                "allowed_tools": [],
                "denied_tools": [],
                "plan_tools": [],
                "env": null
            }
        ]
    }
}
```

[gopls_server]: https://go.dev/gopls/features/mcp
