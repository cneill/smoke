package main

import (
	"fmt"
	"strings"

	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/providers"
	"github.com/urfave/cli/v3"
)

const (
	FlagDebug        = "debug"
	FlagEffort       = "effort"
	FlagMaxTokens    = "max-tokens"
	FlagModel        = "model"
	FlagNoStream     = "no-stream"
	FlagSessionName  = "session"
	FlagProvider     = "provider"
	FlagTemperature  = "temperature"
	FlagMaxTurns     = "max-turns"
	FlagNoGit        = "no-git"
	FlagAnthropicKey = "anthropic-api-key"
	FlagGoogleKey    = "google-api-key"
	FlagOpenAIKey    = "openai-api-key"
	FlagXAIKey       = "xai-api-key"
	FlagOllamaHost   = "ollama-host"

	EnvDebug        = "SMOKE_DEBUG"
	EnvEffort       = "SMOKE_EFFORT"
	EnvMaxTokens    = "SMOKE_MAX_TOKENS"
	EnvModel        = "SMOKE_MODEL"
	EnvNoStream     = "SMOKE_NO_STREAM"
	EnvSessionName  = "SMOKE_SESSION"
	EnvProvider     = "SMOKE_PROVIDER"
	EnvTemperature  = "SMOKE_TEMPERATURE"
	EnvMaxTurns     = "SMOKE_MAX_TURNS"
	EnvNoGit        = "SMOKE_NO_GIT"
	EnvAnthropicKey = "ANTHROPIC_API_KEY"
	EnvGoogleKey    = "GOOGLE_API_KEY"
	EnvOpenAIKey    = "OPENAI_API_KEY"
	EnvXAIKey       = "XAI_API_KEY"
	EnvOllamaHost   = "OLLAMA_HOST"
)

func flags() []cli.Flag {
	flags := []cli.Flag{} //nolint:prealloc
	flags = append(flags, localConfigFlags()...)
	flags = append(flags, llmConfigFlags()...)
	flags = append(flags, providerFlags()...)
	flags = append(flags, oneShotFlags()...)

	return flags
}

func oneShotFlags() []cli.Flag {
	category := "One-shot"

	return []cli.Flag{
		&cli.IntFlag{
			Name:     FlagMaxTurns,
			Usage:    "Max tool-call rounds when running a one-shot prompt from stdin",
			Category: category,
			Sources:  cli.EnvVars(EnvMaxTurns),
			Value:    50,
		},
	}
}

func localConfigFlags() []cli.Flag {
	category := "Local Configuration"

	return []cli.Flag{
		&cli.BoolFlag{
			Name:     FlagDebug,
			Usage:    "Enable debug logging.",
			Category: category,
			Aliases:  []string{"D"},
			Sources:  cli.EnvVars(EnvDebug),
		},
		&cli.StringFlag{
			Name:     FlagSessionName,
			Usage:    "The `NAME` of the session, which will be used to derive the log file and plan file names",
			Category: category,
			Aliases:  []string{"s"},
			Sources:  cli.EnvVars(EnvSessionName),
			Value:    "session",
		},
		&cli.BoolFlag{
			Name:     FlagNoGit,
			Usage:    "Disable the check for a git repository in the project path, and the use of repo root as the project path when within a git repository",
			Category: category,
			Sources:  cli.EnvVars(EnvNoGit),
			Value:    false,
		},
	}
}

func llmConfigFlags() []cli.Flag {
	category := "LLM Configuration"
	registry := providers.All()

	return []cli.Flag{
		&cli.StringFlag{
			Name:     FlagEffort,
			Usage:    "The effort used for 'thinking'. Varies by provider.",
			Category: category,
			Aliases:  []string{"e"},
			Sources:  cli.EnvVars(EnvEffort),
		},
		&cli.StringFlag{
			Name:     FlagModel,
			Usage:    "The provider's model to use, or an alias for it",
			Category: category,
			Aliases:  []string{"m"},
			Sources:  cli.EnvVars(EnvModel),
		},
		&cli.StringFlag{
			Name:     FlagProvider,
			Usage:    "One of the following: " + strings.Join(registry.Names(), ", "),
			Category: category,
			Aliases:  []string{"p"},
			Sources:  cli.EnvVars(EnvProvider),
			Required: true,
		},
		&cli.Int64Flag{
			Name:     FlagMaxTokens,
			Usage:    "The max tokens to return in any given response",
			Category: category,
			Aliases:  []string{"t"},
			Sources:  cli.EnvVars(EnvMaxTokens),
			Value:    16384,
		},
		&cli.BoolFlag{
			Name:     FlagNoStream,
			Usage:    "Disable streamed responses",
			Category: category,
			Aliases:  []string{"S"},
			Sources:  cli.EnvVars(EnvNoStream),
		},
		&cli.Float64Flag{
			Name:     FlagTemperature,
			Usage:    "The temperature value to use with the model",
			Category: category,
			Aliases:  []string{"T"},
			Sources:  cli.EnvVars(EnvTemperature),
			Value:    1.0,
		},
	}
}

func providerFlags() []cli.Flag {
	category := "Providers"

	return []cli.Flag{
		&cli.StringFlag{
			Name:     FlagAnthropicKey,
			Category: category,
			Usage:    fmt.Sprintf("The API key for Anthropic. Required when provider is %q", llms.LLMTypeClaude),
			Sources:  cli.EnvVars(EnvAnthropicKey),
		},
		&cli.StringFlag{
			Name:     FlagGoogleKey,
			Category: category,
			Usage:    fmt.Sprintf("The API key for Google. Required when provider is %q", llms.LLMTypeGemini),
			Sources:  cli.EnvVars(EnvGoogleKey),
		},
		&cli.StringFlag{
			Name:     FlagOpenAIKey,
			Category: category,
			Usage:    fmt.Sprintf("The API key for OpenAI. Required when provider is %q", llms.LLMTypeChatGPT),
			Sources:  cli.EnvVars(EnvOpenAIKey),
		},
		&cli.StringFlag{
			Name:     FlagXAIKey,
			Category: category,
			Usage:    fmt.Sprintf("The API key for xAI. Required when provider is %q", llms.LLMTypeGrok),
			Sources:  cli.EnvVars(EnvXAIKey),
		},
		&cli.StringFlag{
			Name:     FlagOllamaHost,
			Category: category,
			Usage:    fmt.Sprintf("The base URL for the Ollama API. Used when provider is %q", llms.LLMTypeOllama),
			Sources:  cli.EnvVars(EnvOllamaHost),
			Value:    "http://localhost:11434/v1",
		},
	}
}
