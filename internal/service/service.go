package service

import (
	"context"
	"regexp"
	"sync"
	"time"

	"njk_go/internal/client/ai"
	"njk_go/internal/client/bbh"
	httpclient "njk_go/internal/client/http"
	"njk_go/internal/client/imagegen"
	"njk_go/internal/client/imagestore"
	"njk_go/internal/client/pgstore"
	"njk_go/internal/config"
	"njk_go/internal/napcat"
	"njk_go/internal/util/unapcat"
	"njk_go/internal/util/urand"
)

type AICompleter interface {
	Complete(ctx context.Context, systemPrompt string, userPrompt string, temperature *float64) (string, error)
	CompleteMessages(ctx context.Context, messages []ai.ChatMessage, temperature *float64) (string, error)
	CompleteMultimodal(ctx context.Context, systemPrompt string, text string, imageURLs []string, temperature *float64) (string, error)
}

type Service struct {
	cfg             config.Config
	store           *pgstore.Store
	aiClient        AICompleter
	freeAIClient    AICompleter
	imageGenClient  *imagegen.Client
	bbhClient       *bbh.BBHClient
	httpClient      *httpclient.HttpClient
	imageStore      *imagestore.ImageStoreClient
	commands        []compiledCommand
	commandMap      map[commandKey]compiledCommand
	pending         *pendingRequests
	lastAIMu        sync.Mutex
	lastAI          map[string]time.Time
	njkAnchorMu     sync.Mutex
	njkAnchors      map[string]njkHistoryAnchor
	memeInFlightMu    sync.Mutex
	memeInFlight      map[string]struct{}
	memeTagInFlightMu sync.Mutex
	memeTagInFlight   map[int64]struct{}
	contextUpdateMu   sync.Mutex
	contextLocks    map[string]*sync.Mutex
}

func NewService(cfg config.Config, store *pgstore.Store, aiClient AICompleter, freeAIClient AICompleter, imageGenClient *imagegen.Client, bbhClient *bbh.BBHClient) *Service {
	defs := commandDefs(cfg.BotUserID)
	commands := make([]compiledCommand, 0, len(defs))
	commandMap := make(map[commandKey]compiledCommand, len(defs))
	service := &Service{
		cfg:            cfg,
		store:          store,
		aiClient:       aiClient,
		freeAIClient:   freeAIClient,
		imageGenClient: imageGenClient,
		bbhClient:      bbhClient,
		httpClient:     httpclient.NewClient(15 * time.Second),
		imageStore:     imagestore.NewClient(".", cfg.MyURL),
		pending:        &pendingRequests{items: make(map[string]*pendingRequest)},
		lastAI:         map[string]time.Time{},
		njkAnchors:      map[string]njkHistoryAnchor{},
		memeInFlight:    map[string]struct{}{},
		memeTagInFlight: map[int64]struct{}{},
		contextLocks:    map[string]*sync.Mutex{},
	}
	for _, def := range defs {
		source := def.Pattern
		if def.PatternFunc != nil {
			source = def.PatternFunc(cfg.BotUserID)
		}
		command := compiledCommand{
			Key:                def.Key,
			Pattern:            regexp.MustCompile(source),
			SystemPrompt:       def.SystemPrompt,
			UserPromptTemplate: def.UserPromptTemplate,
			Handler:            service.buildCommandHandler(def.Key),
		}
		commands = append(commands, command)
		commandMap[command.Key] = command
	}
	service.commands = commands
	service.commandMap = commandMap
	return service
}

func (s *Service) IsUserBanned(userID string) bool {
	_, banned := s.cfg.BannedUserIDs[userID]
	return banned
}

func (s *Service) MentionsBot(message napcat.MessagePayload) bool {
	return unapcat.MentionsUser(message, s.cfg.BotUserID)
}

func (s *Service) IsTestMode() bool {
	return s != nil && s.cfg.TestMode
}

func (s *Service) ShouldRandomReply(groupID string) bool {
	if s.IsTestMode() {
		return false
	}
	if _, exists := s.cfg.ProbabilityZeroGroupIDs[groupID]; exists {
		return false
	}
	return urand.Float64() < 0.08
}
