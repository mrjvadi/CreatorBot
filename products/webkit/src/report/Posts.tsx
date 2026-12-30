// The sends of a banner and the sub-reports of a report.

import { BarChart3 } from 'lucide-react'
import { useT } from '../i18n'
import { Link, n, when } from '../lib'
import type { Part, Post } from './api'
import { duration } from './duration'
import { POST_STATES } from './words'

function PostRow({ post }: { post: Post }) {
  const { t } = useT()
  const state = POST_STATES[post.status] ?? { label: post.status, tone: '' }
  const on = post.seconds === undefined ? undefined : post.approx ? t('About {d}', { d: duration(post.seconds, t) }) : duration(post.seconds, t)
  const facts: [string, string | undefined][] = [
    ['Planned time', post.scheduled_at && when(post.scheduled_at)],
    ['Sent time', post.sent_at && when(post.sent_at)],
    [post.deleted ? 'Taken down' : 'Ended at', post.ended_at && when(post.ended_at)],
    ['Time on the channel', on],
    ['Time left', post.remaining === undefined ? undefined : duration(post.remaining, t)],
    ['Messages sent', post.messages > 0 ? n(post.messages) : undefined],
  ]
  return (
    <li className="post-row">
      <div className="post-head">
        <strong>{post.chat}</strong>
        <span className={'pill' + state.tone}>{t(state.label)}</span>
      </div>
      <p className="meta">{post.banner}</p>
      <dl>
        {facts.map(
          ([label, value]) =>
            value && (
              <div key={label}>
                <dt>{t(label)}</dt>
                <dd>{value}</dd>
              </div>
            ),
        )}
      </dl>
      {post.text && (
        <details>
          <summary>{t('What was sent')}</summary>
          <p className="post-text" dir="auto">
            {post.text}
          </p>
        </details>
      )}
      {post.link && (
        <a className="post-link" href={post.link} target="_blank" rel="noreferrer">
          {t('Open the post')}
        </a>
      )}
    </li>
  )
}

export function Posts({ posts, sends }: { posts: Post[]; sends: number }) {
  const { t } = useT()
  return (
    <section className="card">
      <h2 className="post-title">{t('Sends: {n}', { n: n(sends) })}</h2>
      <p className="muted small">{t('Telegram does not tell a bot when someone removes a post by hand.')}</p>
      <ul className="posts">
        {posts.map((p, i) => (
          <PostRow key={i} post={p} />
        ))}
      </ul>
    </section>
  )
}

export function Parts({ parts, base }: { parts: Part[]; base: string }) {
  const { t } = useT()
  return (
    <section className="card pad-0">
      <h2 className="post-title parts-title">{t('Sub-reports')}</h2>
      {parts.map((p) => (
        <Link key={p.id} to={`${base}/${p.id}`} className="code-row run-row">
          <span className="row-ico" aria-hidden>
            <BarChart3 />
          </span>
          <div className="grow">
            <div className="title">{p.label}</div>
            <div className="meta">
              {p.joined !== undefined && <span>{t('{n} joined', { n: n(p.joined) })}</span>}
              <bdi dir="ltr">{p.id}</bdi>
            </div>
          </div>
        </Link>
      ))}
    </section>
  )
}
