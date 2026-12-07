import { CheckIcon, CopyIcon, XIcon } from 'lucide-react'
import { memo, useEffect, useState } from 'react'
import { getFile } from '../../../api/repo/code'
import { providerName } from '../../../components/repo/provider/providerName'
import { sourceUrl } from '../../../components/repo/sourceLinks'
import { CodeView } from '../../../components/source/CodeView'
import { Button } from '../../../components/ui/controls/button'
import { LoadError } from '../../../components/ui/feedback/load-error'
import { SkeletonText } from '../../../components/ui/feedback/skeleton'
import { cn } from '../../../lib/style/cn'
import { useApi } from '../../../lib/useApi'
import type { Citation } from '../../../types/repo/code'
import type { Repo } from '../../../types/repo/repo'

/**
 * The cited lines in their file (the whole file when no lines are cited) at the snapshot, of commit sha, they cite:
 * a conversation's, beside its answers, or the wiki's, in a drawer that onClose closes.
 * Memoised: an answer streaming beside it does not draw the whole file again on every frame.
 */
export const CitedFile = memo(function CitedFile({
  repo,
  snapshot,
  sha,
  citation,
  lineRevealRequest,
  onClose,
  className,
}: {
  repo: Repo
  snapshot: string
  sha: string
  citation: Pick<Citation, 'path'> & Partial<Citation>
  lineRevealRequest?: number
  onClose?: () => void
  className?: string
}) {
  const { data, error, reload } = useApi(`${repo.id}:${snapshot}:${citation.path}`, () =>
    getFile(repo.id, citation.path, snapshot),
  )
  const [copy, setCopy] = useState<'' | '已複製' | '複製失敗'>('')
  useEffect(() => {
    if (!copy) return
    const t = setTimeout(() => setCopy(''), 1500) // a transient tick, or cross
    return () => clearTimeout(t)
  }, [copy])
  return (
    <div className={cn('flex h-full flex-col overflow-hidden rounded-lg border bg-code', className)}>
      <div className="flex min-h-11 items-center gap-2.5 border-b bg-card py-1 pr-2 pl-4 font-mono text-[12.5px]">
        <span className="max-w-[40%] truncate text-muted-foreground">
          {repo.owner}/{repo.name}
        </span>
        <span className="min-w-0 flex-1 truncate">{citation.path}</span>
        <Button
          variant="ghost"
          size="icon-sm"
          className="text-muted-foreground"
          aria-label="複製路徑"
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(citation.path) // no clipboard outside https or localhost, or permission denied
              setCopy('已複製')
            } catch {
              setCopy('複製失敗')
            }
          }}
        >
          {copy === '已複製' ? (
            <CheckIcon className="size-3.5" />
          ) : copy ? (
            <XIcon className="size-3.5" />
          ) : (
            <CopyIcon className="size-3.5" />
          )}
        </Button>
        <span className="sr-only" role="status">
          {copy}
        </span>
        {onClose && (
          <Button variant="ghost" size="icon-sm" className="text-muted-foreground" aria-label="關閉" onClick={onClose}>
            <XIcon className="size-3.5" />
          </Button>
        )}
      </div>
      {error ? (
        <LoadError className="m-0 p-4" error={error} onRetry={reload}>
          <a
            className="text-sm text-brand underline underline-offset-4"
            href={sourceUrl(repo, sha, citation.path, citation.startLine, citation.endLine)}
            target="_blank"
            rel="noreferrer"
          >
            在 {providerName(repo.provider)} 開啟
          </a>
        </LoadError>
      ) : data ? (
        <CodeView
          label={citation.path}
          content={data.content}
          language={data.language}
          startLine={citation.startLine}
          endLine={citation.endLine}
          lineRevealRequest={lineRevealRequest}
        />
      ) : (
        <SkeletonText className="px-4" />
      )}
    </div>
  )
})
