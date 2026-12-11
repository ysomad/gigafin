-- +goose Up
ALTER TABLE categories ADD COLUMN icon_kind TEXT;
ALTER TABLE categories ADD COLUMN icon TEXT;
ALTER TABLE categories ADD COLUMN icon_color TEXT;

CREATE TABLE category_icons (
    category_id  INTEGER PRIMARY KEY REFERENCES categories(id) ON DELETE CASCADE,
    content_type TEXT    NOT NULL,
    data         BLOB    NOT NULL
) STRICT;

-- +goose Down
DROP TABLE category_icons;

ALTER TABLE categories DROP COLUMN icon_color;
ALTER TABLE categories DROP COLUMN icon;
ALTER TABLE categories DROP COLUMN icon_kind;
