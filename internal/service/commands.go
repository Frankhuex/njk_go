package service

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"njk_go/internal/napcat"
	"njk_go/internal/util/utext"
)

func (s *Service) MatchCommand(rawMessage string) *CommandMatch {
	for i := len(s.commands) - 1; i >= 0; i-- {
		groups := s.commands[i].Pattern.FindStringSubmatch(rawMessage)
		if groups != nil {
			return &CommandMatch{
				Command: s.commands[i],
				Groups:  groups,
			}
		}
	}
	return nil
}

func (s *Service) commandByKey(key commandKey) *CommandMatch {
	command, ok := s.commandMap[key]
	if !ok {
		return nil
	}
	return &CommandMatch{
		Command: command,
		Groups:  []string{},
	}
}

func (s *Service) ExecuteCommand(ctx context.Context, cmdCtx CommandContext, match *CommandMatch) (*OutboundAction, error) {
	if match == nil {
		return nil, nil
	}
	return s.handleMatchedCommand(ctx, cmdCtx, *match)
}

func (s *Service) handleMatchedCommand(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
	if match.Command.Handler == nil {
		return nil, nil
	}
	return match.Command.Handler(ctx, cmdCtx, match)
}

func (s *Service) NJKCommand() *CommandMatch {
	return s.commandByKey(commandNJK)
}

func (s *Service) buildCommandHandler(key commandKey) commandHandler {
	switch key {
	case commandSummarize, commandAnalyze, commandHaiku, commandWuzhiyin, commandMost, commandVS, commandCCB, commandXmas:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleAIPromptCommand(ctx, cmdCtx, match)
		}
	case commandAI:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleAICommand(ctx, cmdCtx, match)
		}
	case commandNJK:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.GenerateNJKReply(ctx, cmdCtx)
		}
	case commandAIC:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleAICCommand(ctx, cmdCtx)
		}
	case commandContext:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleContextCommand(ctx, cmdCtx.GroupID)
		}
	case commandUpdateContext:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleUpdateContextCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandReport:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleReportCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandFace:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleFaceCommand(ctx, cmdCtx.GroupID, cmdCtx.MessageID, match)
		}
	case commandFaceID:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			targetMessageID := cmdCtx.MessageID
			if cmdCtx.ReplyID != "" {
				targetMessageID = cmdCtx.ReplyID
			}
			return s.handleFaceIDCommand(ctx, cmdCtx.GroupID, targetMessageID, match)
		}
	case commandFaceIDTag:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleFaceIDTagCommand(ctx, cmdCtx.GroupID, cmdCtx.MessageID, match)
		}
	case commandFaceIDAddTag:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleFaceIDAddTagCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandFaceIDDeleteTag:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleFaceIDDeleteTagCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandSearchFace:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleSearchFaceCommand(ctx, cmdCtx.GroupID, cmdCtx.MessageID, match)
		}
	case commandGetFaceID:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleGetFaceIDCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandAllFace:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleAllFaceCommand(ctx, cmdCtx.GroupID)
		}
	case commandSendAllFace:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleSendAllFaceCommand(ctx, cmdCtx.GroupID)
		}
	case commandSend:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return simpleOutbound(cmdCtx.GroupID, utext.UnescapeCQText(match.Groups[1])), nil
		}
	case commandSendJSON:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return handleSendJSONCommand(cmdCtx.GroupID, match.Groups[1]), nil
		}
	case commandJSON:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleJSONCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandFile:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleImageToFileCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandGenerateImage:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleGenerateImageCommand(ctx, cmdCtx, match)
		}
	case commandMeme:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleMemeCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandTag:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleTagCommand(ctx, cmdCtx, match)
		}
	case commandDice:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleDiceCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandSymmetricLeft, commandSymmetricRight, commandSymmetricUp, commandSymmetricDown, commandSymmetricLeftUp, commandSymmetricRightUp, commandSymmetricLeftDown, commandSymmetricRightDown:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleSymmetricCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandQTan:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleQTanCommand(ctx, cmdCtx.GroupID, match)
		}
	case commandHelp:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			if len(match.Groups) < 2 {
				return simpleOutbound(cmdCtx.GroupID, helpTexts[0]), nil
			}
			n, err := strconv.Atoi(match.Groups[1])
			if err != nil || n < 0 || n >= len(helpTexts) {
				return simpleOutbound(cmdCtx.GroupID, "无此帮助条目"), nil
			}
			return simpleOutbound(cmdCtx.GroupID, helpTexts[n]), nil
		}
	case commandModel:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return simpleOutbound(cmdCtx.GroupID, buildModelText(s.cfg)), nil
		}
	case commandServer:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleServerCommand(ctx, cmdCtx.GroupID)
		}
	case commandIP:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleIPCommand(ctx, cmdCtx.GroupID)
		}
	case commandHelpBBH:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return simpleOutbound(cmdCtx.GroupID, helpBBHText), nil
		}
	case commandBBHPlaza, commandBBHBook, commandBBHPara, commandBBHRange, commandBBHAdd, commandBBHAI:
		return func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error) {
			return s.handleBBHCommand(ctx, cmdCtx.GroupID, match)
		}
	default:
		return nil
	}
}

type compiledCommand struct {
	Key          commandKey
	Pattern      *regexp.Regexp
	SystemPrompt string
	// UserPromptTemplate replaces each literal %s with the assembled chat context.
	// Empty templates pass context through; other percent signs remain literal.
	UserPromptTemplate string
	Handler            commandHandler
}

// userPrompt renders before multimodal fallback,
// so every retry receives the same layout. Replacement never interprets context.
func (c compiledCommand) userPrompt(context string) string {
	if c.UserPromptTemplate == "" {
		return context
	}
	return strings.ReplaceAll(c.UserPromptTemplate, "%s", context)
}

type CommandMatch struct {
	Command compiledCommand
	Groups  []string
}

type CommandContext struct {
	GroupID    string
	MessageID  string
	ReplyID    string
	SenderID   string
	RawMessage string
}

func CommandContextFromGroupMessageEvent(event *napcat.GroupMessageEvent) CommandContext {
	if event == nil {
		return CommandContext{}
	}
	senderID := strings.TrimSpace(event.Sender.UserID.String())
	if senderID == "" {
		senderID = strings.TrimSpace(event.UserID.String())
	}
	replyID := ""
	for _, seg := range event.Message.Segments {
		if seg.Type == napcat.SegmentTypeReply {
			if id := strings.TrimSpace(seg.Data.ID.String()); id != "" {
				replyID = id
				break
			}
		}
	}
	return CommandContext{
		GroupID:    event.GroupID.String(),
		MessageID:  event.MessageID.String(),
		ReplyID:    replyID,
		SenderID:   senderID,
		RawMessage: strings.TrimSpace(event.RawMessage),
	}
}

func (m *CommandMatch) Key() string {
	if m == nil {
		return ""
	}
	return string(m.Command.Key)
}

type commandHandler func(ctx context.Context, cmdCtx CommandContext, match CommandMatch) (*OutboundAction, error)
