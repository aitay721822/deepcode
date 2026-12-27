ALTER TABLE snapshots ADD COLUMN graph_linked INTEGER NOT NULL DEFAULT 0;

-- Keep the previous startup backfill set. Use the analyzer's grammar languages
-- at this migration, excluding Markdown, which has no grammar.
UPDATE snapshots AS s SET graph_linked = 1
WHERE s.status = 'ready'
  AND EXISTS (SELECT 1 FROM file_edges e WHERE e.snapshot_id = s.id)
  AND NOT (
    EXISTS (
      SELECT 1 FROM source_files f JOIN file_contents c ON c.hash = f.content_hash
      WHERE f.snapshot_id = s.id
        AND f.language IN ('csharp', 'go', 'java', 'javascript', 'python', 'rust', 'tsx', 'typescript')
        AND c.imports IS NOT NULL AND c.calls IS NULL
    )
    AND NOT EXISTS (SELECT 1 FROM call_edges e WHERE e.snapshot_id = s.id)
  );
