-- 0037_brand_mark.up.sql
--
-- A brand's mark: the small square image the sidebar shows beside its name, for light mode and
-- for dark, each a PNG or SVG of at most 256 KB with its type, both or neither. A brand without
-- one shows its app icon, else its full logo, so existing brands need nothing set.

ALTER TABLE brands
    ADD COLUMN mark           BYTEA CHECK (octet_length(mark) <= 262144),
    ADD COLUMN mark_type      TEXT CHECK (mark_type IN ('image/png', 'image/svg+xml')),
    ADD COLUMN mark_dark      BYTEA CHECK (octet_length(mark_dark) <= 262144),
    ADD COLUMN mark_dark_type TEXT CHECK (mark_dark_type IN ('image/png', 'image/svg+xml')),
    ADD CONSTRAINT brands_mark_whole CHECK ((mark IS NULL) = (mark_type IS NULL)),
    ADD CONSTRAINT brands_mark_dark_whole CHECK ((mark_dark IS NULL) = (mark_dark_type IS NULL));
