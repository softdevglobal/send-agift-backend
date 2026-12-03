-- Removed reels and products go back to unpublished states the seller can see.
UPDATE seller.reels SET status = 'archived' WHERE status = 'removed';
ALTER TABLE seller.reels DROP CONSTRAINT IF EXISTS reels_status_check;
ALTER TABLE seller.reels
    ADD CONSTRAINT reels_status_check
    CHECK (status IN ('draft', 'published', 'archived'));

UPDATE seller.products SET status = 'rejected' WHERE status = 'removed';
ALTER TABLE seller.products DROP CONSTRAINT IF EXISTS products_status_check;
ALTER TABLE seller.products
    ADD CONSTRAINT products_status_check
    CHECK (status IN ('draft', 'published', 'paused', 'rejected'));

DROP TABLE IF EXISTS moderation.blocks;
DROP TABLE IF EXISTS moderation.reports;
DROP SCHEMA IF EXISTS moderation;
