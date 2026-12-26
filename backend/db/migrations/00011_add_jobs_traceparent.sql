-- +goose Up
-- The trace of the request that queued the job, in the W3C "traceparent" format,
-- so the worker can continue it. NULL when tracing is off. It only serves
-- diagnosis: the code works the same without it. 55 is the length of the format.
ALTER TABLE jobs
    ADD COLUMN traceparent TEXT,
    ADD CONSTRAINT jobs_traceparent_length CHECK (char_length(traceparent) <= 55);

-- +goose Down
ALTER TABLE jobs DROP COLUMN traceparent;
