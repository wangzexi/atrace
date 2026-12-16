import Chats from '../../../Chats/Chats'
import { ChatCard } from '../../../Chats/ChatRenderer'
import type { Renderer } from './index'

// A conversation: a card with its title and latest words, and a page that reads the whole of it. The page
// loads the conversation itself (it reloads when the branch or the public switch changes, and windows the scroll).
export const conversation: Renderer = {
  name: 'conversation',
  match: { kind: ['Chat'] },
  card: ChatCard,
  page: ({ entry, targetDay }) => <Chats id={Number(entry.ref.slice(1))} targetDay={targetDay} />,
}
