-- Format 1.1 (docs/msgbase-spec.md, Sections 5 and 10): indexes for the
-- foreign keys that point at messages, so deleting one does not scan the
-- whole table. One statement a line: an upgrade skips an index that is
-- already there.
CREATE INDEX messages_reply_to ON messages(reply_to_id) WHERE reply_to_id IS NOT NULL;
CREATE INDEX messages_copy_of  ON messages(copy_of_id)  WHERE copy_of_id  IS NOT NULL;
