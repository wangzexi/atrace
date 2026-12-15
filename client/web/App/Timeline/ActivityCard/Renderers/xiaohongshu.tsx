import emojis from './xiaohongshu-emoji.json'
import { emojiRenderer } from './Emoji'
import { links } from './plain'
import type { Renderer } from './index'

const emoji = emojiRenderer(emojis)
const xiaohongshu: Renderer = {
  name: 'xiaohongshu', match: { source: ['xiaohongshu*'] },
  text: (post) => emoji.text(post.content).flatMap((node) => typeof node === 'string' ? links(node) : [node]),
}
export default xiaohongshu
