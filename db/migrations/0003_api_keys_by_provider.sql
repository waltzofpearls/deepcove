-- API keys are kept for each model provider now, not for each agent. A key saved for Claude Code becomes
-- the Anthropic key, and one saved for Codex becomes the OpenAI key.
INSERT INTO settings (key, value)
    SELECT 'api-key/anthropic', value FROM settings WHERE key = 'api-key/claude'
    ON CONFLICT (key) DO NOTHING;
INSERT INTO settings (key, value)
    SELECT 'api-key/openai', value FROM settings WHERE key = 'api-key/codex'
    ON CONFLICT (key) DO NOTHING;
DELETE FROM settings WHERE key IN ('api-key/claude', 'api-key/codex');
