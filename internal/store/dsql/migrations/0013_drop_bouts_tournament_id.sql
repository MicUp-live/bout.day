-- Drops tournament_id from already-created databases so they match the guide bouts DDL, which has no tournament entity.
ALTER TABLE bouts DROP COLUMN IF EXISTS tournament_id
