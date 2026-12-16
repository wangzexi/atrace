import emojis from './weibo-emoji.json'
import { emojiRenderer } from './Emoji'
import { links } from './plain'
import type { Body } from './body'

const emoji = emojiRenderer(emojis, { 黑線: '黑线', 淚: '泪' })
export const weiboBody: Body = {
  text: (post) => emoji.text(post.content).flatMap((node) => (typeof node === 'string' ? links(node) : [node])),
}
