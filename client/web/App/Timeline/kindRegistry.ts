import ActivityCard from './ActivityCard/ActivityCard'
import { ChatCard } from '../Chats/ChatRenderer'
import Chats from '../Chats/Chats'

export const postKind = { card: ActivityCard, detail: ActivityCard, conversation: false }
export const chatKind = { card: ChatCard, detail: Chats, conversation: true }
const kinds = { Chat: chatKind }
export function pickKind(kind: string) {
  return kinds[kind as keyof typeof kinds] ?? postKind
}
