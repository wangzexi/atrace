import { useState, type FormEvent } from 'react'
import { logIn } from './api'

// The owner logs in with their token, the one the command line uses.
export default function Login({ onSuccess }: { onSuccess: () => void }) {
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    const token = new FormData(event.currentTarget).get('token')
    setError('')
    setPending(true)
    try {
      if (await logIn(typeof token === 'string' ? token : '')) onSuccess()
      else setError('令牌不对。')
    } catch {
      setError('登录失败，请重试。')
    } finally {
      setPending(false)
    }
  }

  return (
    <section className="account-view login" aria-labelledby="login-title">
      <h2 id="login-title">登录</h2>
      <form onSubmit={submit}>
        <div className="account-field">
          <label htmlFor="token">令牌</label>
          <input id="token" name="token" type="password" autoComplete="current-password" required />
        </div>
        {error && <p role="alert">{error}</p>}
        <button className="account-button account-button--primary" type="submit" disabled={pending}>
          {pending ? '登录中…' : '登录'}
        </button>
      </form>
    </section>
  )
}
