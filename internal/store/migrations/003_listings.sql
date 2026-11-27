-- The entries each source returned in its latest successful listing of a category.
CREATE TABLE listings (
    category TEXT NOT NULL,
    source TEXT NOT NULL,
    source_id TEXT NOT NULL,
    PRIMARY KEY (category, source, source_id),
    FOREIGN KEY (source, source_id) REFERENCES entries(source, source_id) ON DELETE CASCADE
);
