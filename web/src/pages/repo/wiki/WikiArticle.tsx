import { ChevronRightIcon } from 'lucide-react'
import { useLayoutEffect, useRef } from 'react'
import { Mermaid } from '../../../components/source/diagram/Mermaid'
import { Markdown } from '../../../components/source/Markdown'
import { SkeletonText } from '../../../components/ui/feedback/skeleton'
import { decode, headingId } from '../../../lib/url'
import type { Repo } from '../../../types/repo/repo'
import type { WikiPage } from '../../../types/repo/wiki'
import type { TocItem } from './Toc'

function headingText(heading: HTMLElement) {
  const label = heading.cloneNode(true) as HTMLElement
  for (const host of label.querySelectorAll('[data-link-host]')) host.remove()
  return label.textContent ?? ''
}

/**
 * A wiki page; one without content is still being written (writing: a wiki job is queued or running),
 * or never was. Its sections are numbered (source.css, .wiki).
 */
export function WikiArticle({
  page,
  repo,
  writing,
  onToc,
  onCite,
}: {
  page: WikiPage
  repo: Repo
  writing: boolean
  onToc: (t: TocItem[]) => void
  onCite: (path: string, start?: number, end?: number) => void
}) {
  const ref = useRef<HTMLElement>(null)
  const scrolled = useRef<{ content: string; hash: string } | null>(null)
  // Headings get their ids and outline labels from their text, without the displayed link hosts.
  useLayoutEffect(() => {
    const hash = location.hash
    const used = new Set<string>()
    const name = (h: HTMLElement, text: string) => {
      // A repeated heading is numbered as on GitHub (overview, overview-1), so a link written for it reaches it.
      const base = headingId(text)
      let id = base
      for (let n = 1; used.has(id); n++) id = `${base}-${n}`
      used.add(id)
      h.id = id
      h.tabIndex = -1 // a link to it moves focus there, so Tab goes on from the section
      return id
    }
    const headings = (selector: string) => [...(ref.current?.querySelectorAll<HTMLElement>(selector) ?? [])]
    const items = headings('.markdown h2:not(section[data-footnotes] > h2), .markdown h3').map((h) => {
      const text = headingText(h)
      return { id: name(h, text), text, level: h.tagName === 'H3' ? 3 : 2 }
    })
    // Deeper headings are linked to but stay out of the outline; named after it, they never take a section's id.
    for (const h of headings('.markdown h4, .markdown h5, .markdown h6')) name(h, headingText(h))
    let cancelled = false
    const raw = hash.slice(1)
    const target = document.getElementById(raw) ?? document.getElementById(decode(raw))
    if (
      target &&
      ref.current?.contains(target) &&
      (scrolled.current?.content !== page.content || scrolled.current.hash !== hash)
    ) {
      const scroll = () => {
        if (cancelled || location.hash !== hash) return
        target.scrollIntoView({ block: 'start' })
        scrolled.current = { content: page.content, hash }
      }
      requestAnimationFrame(() => {
        if (document.fonts) void document.fonts.ready.then(scroll)
        else scroll()
      })
    }
    onToc(items)
    return () => {
      cancelled = true
    }
  }, [page.content, onToc])
  // Its plan's files first, then any other file it cites (a section's shared sources).
  const files = [...new Set([...(page.files ?? []), ...page.citations.map((c) => c.path)])]
  return (
    <article ref={ref} className="wiki">
      <h1 className="mb-7 font-serif text-[clamp(2rem,3.6vw,2.75rem)] leading-[1.08] font-medium tracking-[-0.02em] [overflow-wrap:anywhere]">
        {page.title}
      </h1>
      {files.length > 0 && (
        <details className="group mb-9 rounded-lg border bg-card">
          <summary className="flex cursor-pointer list-none items-center gap-2.5 px-4 py-3 font-mono text-[11.5px] font-medium tracking-[0.12em] uppercase [&::-webkit-details-marker]:hidden">
            <ChevronRightIcon className="size-3.5 text-brand transition-transform group-open:rotate-90" />{' '}
            相關原始碼檔案
            <span className="ml-auto text-muted-foreground">{files.length}</span>
          </summary>
          <ul className="border-t border-dashed py-3 pr-4 pl-10 font-mono text-[12.5px] leading-[2]">
            {files.map((f) => (
              <li key={f}>
                <button
                  type="button"
                  className="text-left [overflow-wrap:anywhere] text-muted-foreground hover:text-brand hover:underline"
                  onClick={() => onCite(f)}
                >
                  {f}
                </button>
              </li>
            ))}
          </ul>
        </details>
      )}
      {page.diagram && (
        <figure className="mb-9">
          <Mermaid code={page.diagram} label="資料夾之間的 import 關係" />
          <figcaption className="-mt-2 text-center font-mono text-[12.5px] text-muted-foreground">
            資料夾之間的 import 關係，依程式碼繪製
          </figcaption>
        </figure>
      )}
      {page.content ? (
        <Markdown
          text={page.content}
          citations={page.citations}
          repo={repo}
          onCite={(c) => onCite(c.path, c.startLine, c.endLine)}
        />
      ) : writing ? (
        <SkeletonText lines={8} />
      ) : (
        <p className="font-serif text-[17px] text-muted-foreground italic">這個頁面未能產生。</p>
      )}
    </article>
  )
}
