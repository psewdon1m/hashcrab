ALTER TABLE request_facts ADD COLUMN mcp_operation TEXT NOT NULL DEFAULT '';
ALTER TABLE request_facts ADD COLUMN mcp_results INTEGER NOT NULL DEFAULT 0 CHECK(mcp_results BETWEEN 0 AND 36);
ALTER TABLE request_facts ADD COLUMN ai_referrer TEXT NOT NULL DEFAULT '';

