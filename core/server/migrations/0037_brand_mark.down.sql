-- 0037_brand_mark.down.sql
--
-- Brands lose their marks; the app icon or full logo shows in their place again.

ALTER TABLE brands
    DROP CONSTRAINT brands_mark_whole,
    DROP CONSTRAINT brands_mark_dark_whole,
    DROP COLUMN mark,
    DROP COLUMN mark_type,
    DROP COLUMN mark_dark,
    DROP COLUMN mark_dark_type;
