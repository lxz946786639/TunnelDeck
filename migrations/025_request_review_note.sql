-- 025_request_review_note.sql
-- certificate_requests.review_note：管理员审批时填写的审批信息。
-- 通过/拒绝均可填写；拒绝必填（handler 校验）。
ALTER TABLE certificate_requests ADD COLUMN review_note TEXT NOT NULL DEFAULT '';
