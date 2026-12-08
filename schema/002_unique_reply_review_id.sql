ALTER TABLE review_reply_info
  ADD UNIQUE INDEX uk_review_reply_review_id (review_id),
  ALGORITHM=INPLACE,
  LOCK=NONE;

UPDATE review_info AS review
JOIN review_reply_info AS reply
  ON reply.review_id = review.review_id
  AND reply.store_id = review.store_id
  AND reply.delete_at IS NULL
SET review.has_reply = 1
WHERE review.has_reply = 0
  AND review.delete_at IS NULL;
