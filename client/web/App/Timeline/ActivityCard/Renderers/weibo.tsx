import emojis from './weibo-emoji.json'
import { emojiRenderer } from './Emoji'
import { links } from './plain'
import type { Renderer } from './index'

const emoji = emojiRenderer(emojis, { 黑線: '黑线', 淚: '泪' })
const weibo: Renderer = {
  name: 'weibo', match: { source: ['weibo*'] },
  text: (post) => emoji.text(post.content).flatMap((node) => typeof node === 'string' ? links(node) : [node]),
}
export default weibo
