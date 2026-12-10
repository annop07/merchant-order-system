-- 0003_notification_superseded: the notification consumer no longer shows a
-- customer an event that is older than one it already delivered for the same
-- order (possible when an operator re-queues a dead-lettered event after
-- later events went out). Such events are recorded, but marked superseded
-- instead of being sent.
ALTER TABLE notification_logs ADD COLUMN superseded BOOLEAN NOT NULL DEFAULT false;
