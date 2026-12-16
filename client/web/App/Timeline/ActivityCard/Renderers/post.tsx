import ActivityCard, { PostPage } from '../ActivityCard'
import type { Body } from './body'
import type { Renderer } from './index'

// A renderer for posts: the default post card and post page, with their own way of drawing the words. A
// renderer that wants a different card or page writes a component of its own; this is the shared part,
// not a framework hook.
export function postRenderer(name: string, body: Body, match?: Renderer['match']): Renderer {
  return {
    name,
    match,
    card: (props) => <ActivityCard {...props} body={body} />,
    page: (props) => <PostPage {...props} body={body} />,
  }
}
