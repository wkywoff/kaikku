CREATE INDEX idx_plays_contributors ON plays USING gin ((meta->'contributors') jsonb_path_ops);
CREATE INDEX idx_plays_context_time ON plays (user_id, context_kind, context_id, played_at DESC);
