// Text of a post, cut after six lines with a 显示更多 button.
import { useLayoutEffect, useRef, useState } from 'react'
import type { Post } from '../../../api'
import type { Body } from '../Renderers/body'

const EXCERPT_HEIGHT = 120 // six lines of 20px

// Text of one entry. Long text is cut after six lines, with no ellipsis, and a 显示更多 button
// opens it for good, as X does. The cut falls under the last line that has text: when the sixth
// line is blank, the excerpt ends after the fifth.
export default function Content({
  post,
  clamp,
  more = true,
  body,
}: {
  post: Post
  clamp: boolean
  more?: boolean
  body: Body
}) {
  const content = body.text(post)
  const ref = useRef<HTMLDivElement>(null)
  const [open, setOpen] = useState(false)
  const [excerpt, setExcerpt] = useState<number | null>(null)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || open || !clamp) return
    const top = el.getBoundingClientRect().top
    const range = document.createRange()
    range.selectNodeContents(el)
    let bottom = 0
    for (const rect of range.getClientRects()) {
      if (rect.width > 0 && rect.height > 0 && rect.top - top < EXCERPT_HEIGHT - 1)
        bottom = Math.max(bottom, rect.bottom - top)
    }
    const height = Math.min(EXCERPT_HEIGHT, Math.ceil(bottom))
    setExcerpt(el.scrollHeight > height + 1 ? height : null)
  }, [post.content, body, open, clamp])
  if (!post.content) return null
  return (
    <>
      <div
        ref={ref}
        className={'entry-text' + (body.html ? ' entry-md' : '')}
        data-clamped={clamp && !open}
        style={clamp && !open && excerpt !== null ? { maxHeight: excerpt } : undefined}
        {...(body.html
          ? { dangerouslySetInnerHTML: { __html: content as string } }
          : { children: content })}
      />
      {more && clamp && excerpt !== null && !open && (
        <button className="show-more" type="button" onClick={() => setOpen(true)}>
          显示更多
        </button>
      )}
    </>
  )
}

export function ContentText({ body, text }: { body: Body; text: string }) {
  const content = body.text({ content: text } as Post)
  return body.html ? <div className="entry-md" dangerouslySetInnerHTML={{ __html: content as string }} /> : <>{content}</>
}
