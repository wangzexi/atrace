import emojis from './xiaohongshu-emoji.json'
import { emojiRenderer } from './Emoji'
import { links } from './plain'
import type { Body } from './body'

const emoji = emojiRenderer(emojis)
export const xiaohongshuBody: Body = {
  text: (post) => emoji.text(post.content).flatMap((node) => (typeof node === 'string' ? links(node) : [node])),
}
