ALTER TABLE review_info
  ADD UNIQUE INDEX uk_review_order_id (order_id),
  ALGORITHM=INPLACE,
  LOCK=NONE;
