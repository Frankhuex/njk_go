-- Only the ten backend tables are managed here. Existing unrelated tables are left untouched.
DO $$
BEGIN
    IF current_database() <> 'njk' THEN
        RAISE EXCEPTION 'this script only supports database "njk", current=%', current_database();
    END IF;
END $$;

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS "user" (
    user_id VARCHAR(30) PRIMARY KEY,
    nickname VARCHAR(100) NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_user_nickname
    ON "user" (nickname);

CREATE TABLE IF NOT EXISTS "group" (
    group_id VARCHAR(30) PRIMARY KEY,
    group_name VARCHAR(100) NOT NULL
);

CREATE TABLE IF NOT EXISTS message (
    message_id VARCHAR(30) PRIMARY KEY,
    "time" TIMESTAMP NOT NULL,
    sender_id VARCHAR(30) NULL REFERENCES "user"(user_id) ON DELETE SET NULL,
    group_id VARCHAR(30) NULL REFERENCES "group"(group_id) ON DELETE SET NULL,
    card VARCHAR(100) NULL,
    text TEXT NULL,
    reply_id VARCHAR(30) NULL,
    raw_json JSONB NULL,
    raw_message TEXT NULL
);

CREATE INDEX IF NOT EXISTS idx_message_time
    ON message ("time");

CREATE INDEX IF NOT EXISTS idx_message_group_id
    ON message (group_id);

CREATE INDEX IF NOT EXISTS idx_message_sender_id
    ON message (sender_id);

CREATE INDEX IF NOT EXISTS idx_message_reply_id
    ON message (reply_id);

CREATE INDEX IF NOT EXISTS idx_message_group_time
    ON message (group_id, "time");

CREATE INDEX IF NOT EXISTS idx_message_sender_time
    ON message (sender_id, "time");

CREATE INDEX IF NOT EXISTS idx_message_group_sender_time
    ON message (group_id, sender_id, "time");

CREATE INDEX IF NOT EXISTS idx_message_text_trgm
    ON message USING GIN (text gin_trgm_ops);

CREATE TABLE IF NOT EXISTS at_user (
    id SERIAL PRIMARY KEY,
    message_id VARCHAR(30) NOT NULL REFERENCES message(message_id) ON DELETE CASCADE,
    user_id VARCHAR(30) NOT NULL REFERENCES "user"(user_id) ON DELETE CASCADE,
    CONSTRAINT uq_at_user_message_user UNIQUE (message_id, user_id)
);

CREATE INDEX IF NOT EXISTS idx_at_user_user_message
    ON at_user (user_id, message_id);

CREATE INDEX IF NOT EXISTS idx_at_user_message_id
    ON at_user (message_id);

CREATE INDEX IF NOT EXISTS idx_at_user_user_id
    ON at_user (user_id);

CREATE TABLE IF NOT EXISTS image (
    id SERIAL PRIMARY KEY,
    message_id VARCHAR(30) NOT NULL REFERENCES message(message_id) ON DELETE CASCADE,
    image_hash VARCHAR(100) NOT NULL,
    url TEXT NULL
);

CREATE INDEX IF NOT EXISTS idx_image_message_id
    ON image (message_id);

CREATE INDEX IF NOT EXISTS idx_image_image_hash
    ON image (image_hash);

CREATE TABLE IF NOT EXISTS img_whitelist (
    id SERIAL PRIMARY KEY,
    image_hash VARCHAR(100) NOT NULL UNIQUE
);

-- One row per original meme file. Keywords are space-separated;
-- all four NULL means recognition has not succeeded yet.
CREATE TABLE IF NOT EXISTS meme (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sha256 TEXT NOT NULL,
    phash TEXT NOT NULL,
    file_name TEXT NOT NULL,
    ocr_words TEXT NULL,
    emotion_words TEXT NULL,
    scene_words TEXT NULL,
    visual_words TEXT NULL
);

CREATE INDEX IF NOT EXISTS idx_meme_sha256
    ON meme (sha256);

CREATE INDEX IF NOT EXISTS idx_meme_phash
    ON meme (phash);

-- Queries must use the same expression to use this index.
CREATE INDEX IF NOT EXISTS idx_meme_keywords
    ON meme USING GIN ((
        COALESCE(ocr_words, '') || ' ' ||
        COALESCE(emotion_words, '') || ' ' ||
        COALESCE(scene_words, '') || ' ' ||
        COALESCE(visual_words, '')
    ) gin_trgm_ops);

CREATE TABLE IF NOT EXISTS face (
    face_id VARCHAR(30) PRIMARY KEY,
    tags TEXT NULL,
    describe TEXT NULL,
    emoji_type SMALLINT NULL,
    emoji_char VARCHAR(30) NULL,
    qzone_code VARCHAR(30) NULL
);

ALTER TABLE face
    ADD COLUMN IF NOT EXISTS tags TEXT NULL,
    ADD COLUMN IF NOT EXISTS describe TEXT NULL,
    ADD COLUMN IF NOT EXISTS emoji_type SMALLINT NULL,
    ADD COLUMN IF NOT EXISTS emoji_char VARCHAR(30) NULL,
    ADD COLUMN IF NOT EXISTS qzone_code VARCHAR(30) NULL;

-- Queries must use the same expression to use this index.
CREATE INDEX IF NOT EXISTS idx_face_keywords
    ON face USING GIN ((
        COALESCE(tags, '') || ' ' ||
        COALESCE(describe, '') || ' ' ||
        COALESCE(emoji_char, '')
    ) gin_trgm_ops);

CREATE TABLE IF NOT EXISTS emoji_like (
    id SERIAL PRIMARY KEY,
    message_id VARCHAR(30) NOT NULL,
    user_id VARCHAR(30) NOT NULL,
    face_id VARCHAR(30) NOT NULL REFERENCES face(face_id) ON DELETE RESTRICT
);

CREATE INDEX IF NOT EXISTS idx_emoji_like_message_id
    ON emoji_like (message_id);

CREATE INDEX IF NOT EXISTS idx_emoji_like_user_id
    ON emoji_like (user_id);

CREATE INDEX IF NOT EXISTS idx_emoji_like_face_id
    ON emoji_like (face_id);

CREATE INDEX IF NOT EXISTS idx_emoji_like_message_user
    ON emoji_like (message_id, user_id);

CREATE TABLE IF NOT EXISTS group_context (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    group_id VARCHAR(30) NOT NULL REFERENCES "group"(group_id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    content TEXT NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_group_context_group_version UNIQUE (group_id, version)
);
