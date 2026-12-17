import ReactMarkdown from 'react-markdown'
import rehypeSanitize from 'rehype-sanitize'
import remarkGfm from 'remark-gfm'
import { cn } from '@/lib/utils'

/**
 * Markdown renders untrusted GitHub-flavoured Markdown: no raw HTML, and no
 * remote images, which would tell their server who is looking. An image
 * becomes a link.
 */
export function Markdown({ source, className }: { source: string; className?: string }) {
  return (
    <div
      className={cn(
        'min-w-0 text-body break-words text-primary',
        '[&_p]:my-0 [&_p+p]:mt-3 [&_h1]:mt-5 [&_h1]:mb-2 [&_h1]:text-[17px] [&_h1]:leading-6 [&_h1]:font-semibold [&_h2]:mt-4 [&_h2]:mb-1.5 [&_h2]:text-[15px] [&_h2]:font-semibold [&_h3]:mt-3 [&_h3]:mb-1 [&_h3]:font-semibold',
        '[&>*:first-child]:mt-0 [&>*:last-child]:mb-0 [&_ul]:my-2 [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:my-2 [&_ol]:list-decimal [&_ol]:pl-5 [&_li]:my-0.5 [&_li::marker]:text-muted',
        '[&_.contains-task-list]:list-none [&_.contains-task-list]:pl-0 [&_.task-list-item_input]:mr-2 [&_.task-list-item_input]:accent-[var(--accent-primary)]',
        '[&_a]:text-accent-fg [&_a]:underline [&_a]:decoration-accent/40 [&_a]:underline-offset-2',
        '[&_code]:rounded-xs [&_code]:bg-surface-hover [&_code]:px-1 [&_code]:py-px [&_code]:font-mono [&_code]:text-[12.5px]',
        '[&_pre]:my-3 [&_pre]:overflow-x-auto [&_pre]:rounded-md [&_pre]:border [&_pre]:border-subtle [&_pre]:bg-canvas [&_pre]:p-3 [&_pre]:leading-5 [&_pre_code]:bg-transparent [&_pre_code]:p-0',
        '[&_blockquote]:my-3 [&_blockquote]:border-l-2 [&_blockquote]:border-strong [&_blockquote]:pl-3 [&_blockquote]:text-secondary [&_hr]:my-4 [&_hr]:border-subtle',
        '[&_td]:border [&_td]:border-subtle [&_td]:px-2 [&_td]:py-1 [&_th]:border [&_th]:border-subtle [&_th]:bg-surface-hover [&_th]:px-2 [&_th]:py-1 [&_th]:text-left [&_th]:font-medium',
        className,
      )}
    >
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeSanitize]}
        components={{
          a: ({ node: _, children, ...props }) => (
            <a {...props} target="_blank" rel="noopener noreferrer nofollow">
              {children}
            </a>
          ),
          img: ({ src, alt }) =>
            typeof src === 'string' ? (
              <a href={src} target="_blank" rel="noopener noreferrer nofollow">
                {alt || 'image'}
              </a>
            ) : (
              <>{alt}</>
            ),
          input: ({ node: _, ...props }) => <input {...props} disabled aria-label={props.checked ? 'Done' : 'Not done'} />,
          table: ({ children }) => (
            <div className="my-3 overflow-x-auto">
              <table className="text-[13px]">{children}</table>
            </div>
          ),
        }}
      >
        {source}
      </ReactMarkdown>
    </div>
  )
}
