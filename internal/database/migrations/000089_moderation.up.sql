-- Reporting and blocking, for content people post: reel comments, reviews,
-- reels, products, shops and chat messages. App Store guideline 1.2 asks for
-- a way to flag objectionable content, to block abusive users, and for the
-- team to act on reports within 24 hours.

CREATE SCHEMA IF NOT EXISTS moderation;

-- One row per report. A block also files one (source = 'block'), so the team
-- hears about the content that made someone block its author.
CREATE TABLE IF NOT EXISTS moderation.reports (
    id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reporter_type       text NOT NULL CHECK (reporter_type IN ('customer', 'seller')),
    reporter_id         uuid NOT NULL,
    target_type         text NOT NULL
                        CHECK (target_type IN ('reel_comment', 'review', 'reel', 'product', 'shop', 'message')),
    target_id           uuid NOT NULL,
    -- Who posted the content: a customer or seller id, or the device token of
    -- a guest who commented before sign-in was required.
    reported_user_type  text CHECK (reported_user_type IN ('customer', 'seller', 'guest')),
    reported_user_id    text,
    reason              text NOT NULL
                        CHECK (reason IN ('spam', 'harassment', 'hate', 'sexual', 'violence',
                                          'scam', 'illegal', 'other', 'blocked')),
    details             text CHECK (char_length(details) <= 1000),
    -- The content as the reporter saw it, kept if it is later edited or removed.
    content_snapshot    text,
    source              text NOT NULL DEFAULT 'report' CHECK (source IN ('report', 'block')),
    status              text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'actioned', 'dismissed')),
    removed_content     boolean NOT NULL DEFAULT false,
    suspended_user      boolean NOT NULL DEFAULT false,
    resolution_note     text CHECK (char_length(resolution_note) <= 1000),
    resolved_by         uuid REFERENCES admin.admin_users (id) ON DELETE SET NULL,
    resolved_at         timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now()
);

-- Reporting the same thing twice while it waits adds nothing.
CREATE UNIQUE INDEX IF NOT EXISTS uq_reports_open_per_reporter
    ON moderation.reports (reporter_type, reporter_id, target_type, target_id)
    WHERE status = 'open';

CREATE INDEX IF NOT EXISTS idx_reports_status_created
    ON moderation.reports (status, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_reports_target
    ON moderation.reports (target_type, target_id);

CREATE INDEX IF NOT EXISTS idx_reports_reported_user
    ON moderation.reports (reported_user_type, reported_user_id);

-- Who has blocked whom. A blocked person's comments, reviews, reels and shops
-- disappear for the blocker, and neither can message the other.
CREATE TABLE IF NOT EXISTS moderation.blocks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    blocker_type  text NOT NULL CHECK (blocker_type IN ('customer', 'seller')),
    blocker_id    uuid NOT NULL,
    blocked_type  text NOT NULL CHECK (blocked_type IN ('customer', 'seller', 'guest')),
    blocked_id    text NOT NULL,
    -- The name the blocker saw, for their list of blocked people. An
    -- anonymous commenter stays under their nickname.
    blocked_label text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (blocker_type, blocker_id, blocked_type, blocked_id),
    CHECK (NOT (blocker_type = blocked_type AND blocker_id::text = blocked_id))
);

CREATE INDEX IF NOT EXISTS idx_blocks_blocked
    ON moderation.blocks (blocked_type, blocked_id);

-- A reel or product the team removed. Public lists only show 'published',
-- so 'removed' disappears everywhere, and the seller cannot republish it.
ALTER TABLE seller.reels DROP CONSTRAINT IF EXISTS reels_status_check;
ALTER TABLE seller.reels
    ADD CONSTRAINT reels_status_check
    CHECK (status IN ('draft', 'published', 'archived', 'removed'));

ALTER TABLE seller.products DROP CONSTRAINT IF EXISTS products_status_check;
ALTER TABLE seller.products
    ADD CONSTRAINT products_status_check
    CHECK (status IN ('draft', 'published', 'paused', 'rejected', 'removed'));
