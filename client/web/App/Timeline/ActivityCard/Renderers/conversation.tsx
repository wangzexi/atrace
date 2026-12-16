import Chats from '../../../Chats/Chats'
import { ChatCard } from '../../../Chats/ChatRenderer'
import type { Renderer } from './index'

// A conversation: a card with its title and latest words, and a page that shows the whole of it. The page is
// drawn from the entry the shell read: the messages are the replies.
export const conversation: Renderer = {
  name: 'conversation',
  match: { kind: ['Chat'] },
  card: ChatCard,
  page: Chats,
}
