import { useCallback, useEffect, useRef } from 'react'
import livePhotosKitUrl from 'livephotoskit/livephotoskit.js?url'

type LivePhotoPlayer = HTMLElement & {
  play: () => boolean
  stop: () => void
  addEventListener: (type: string, listener: EventListener) => void
}

type LivePhotosKit = {
  augmentElementAsPlayer: (
    element: HTMLElement,
    options: Record<string, unknown>,
  ) => LivePhotoPlayer
  LivePhotoBadge: new (options: Record<string, unknown>) => {
    element: HTMLCanvasElement
    appendTo: (parent: HTMLElement) => void
  }
  PlaybackStyle: { FULL: string }
}

declare global {
  interface Window {
    LivePhotosKit?: LivePhotosKit
  }
}

let livePhotosKitPromise: Promise<LivePhotosKit> | null = null

function loadLivePhotosKit(): Promise<LivePhotosKit> {
  if (window.LivePhotosKit) return Promise.resolve(window.LivePhotosKit)
  if (livePhotosKitPromise) return livePhotosKitPromise

  livePhotosKitPromise = new Promise((resolve, reject) => {
    const script = document.createElement('script')
    script.src = livePhotosKitUrl
    script.async = true
    script.onload = () => {
      if (window.LivePhotosKit) resolve(window.LivePhotosKit)
      else reject(new Error('LivePhotosKit did not initialize'))
    }
    script.onerror = () => {
      livePhotosKitPromise = null
      reject(new Error('LivePhotosKit failed to load'))
    }
    document.head.append(script)
  })
  return livePhotosKitPromise
}

export default function LivePhoto({
  photoSrc,
  videoSrc,
  index,
}: {
  photoSrc: string
  videoSrc: string
  index: number
}) {
  const rootRef = useRef<HTMLDivElement>(null)
  const playerTargetRef = useRef<HTMLDivElement>(null)
  const kitRef = useRef<LivePhotosKit | null>(null)
  const playerRef = useRef<LivePhotoPlayer | null>(null)
  const badgeElementRef = useRef<HTMLCanvasElement | null>(null)
  const playRequestedRef = useRef(false)

  const startPlayback = useCallback((kit: LivePhotosKit) => {
    const target = playerTargetRef.current
    if (!target) return
    let player = playerRef.current
    if (!player) {
      const created = kit.augmentElementAsPlayer(target, {
        photoSrc,
        videoSrc,
        effectType: 'live',
        playbackStyle: kit.PlaybackStyle.FULL,
        showsNativeControls: false,
        proactivelyLoadsVideo: false,
      })
      player = created
      playerRef.current = created
      created.addEventListener('canplay', () => {
        if (playRequestedRef.current) created.play()
      })
    }
    player.play()
  }, [photoSrc, videoSrc])

  useEffect(() => {
    let mounted = true
    const root = rootRef.current
    const target = playerTargetRef.current
    if (!root || !target) return

    void loadLivePhotosKit()
      .then((kit) => {
        if (!mounted) return
        kitRef.current = kit
        const badge = new kit.LivePhotoBadge({
          label: '',
          height: 24,
          backgroundColor: 'rgba(0, 0, 0, 0)',
          itemColor: 'rgb(255, 255, 255)',
          playbackStyle: kit.PlaybackStyle.FULL,
          shouldAddEventListeners: false,
        })
        badge.appendTo(root)
        badgeElementRef.current = badge.element
        badge.element.setAttribute('role', 'img')
        badge.element.setAttribute('aria-label', 'Live Photo')
        if (playRequestedRef.current) startPlayback(kit)
      })
      .catch(() => {
        // Keep the still image visible if Apple's web player cannot be reached.
      })

    return () => {
      mounted = false
      playRequestedRef.current = false
      kitRef.current = null
      playerRef.current?.stop()
      playerRef.current = null
      badgeElementRef.current?.remove()
      badgeElementRef.current = null
      target.replaceChildren()
    }
  }, [photoSrc, startPlayback, videoSrc])

  function play() {
    playRequestedRef.current = true
    rootRef.current?.classList.add('is-playing')
    if (kitRef.current) startPlayback(kitRef.current)
  }

  function stop() {
    playRequestedRef.current = false
    rootRef.current?.classList.remove('is-playing')
    playerRef.current?.stop()
  }

  return (
    <div
      ref={rootRef}
      className="entry-image entry-live-photo"
      role="button"
      tabIndex={0}
      aria-label={`播放实况照片 ${index + 1}`}
      onMouseEnter={play}
      onMouseLeave={stop}
      onClick={(event) => {
        event.stopPropagation()
        play()
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault()
          play()
        }
      }}
    >
      <img
        className="entry-live-still"
        src={photoSrc}
        alt={`实况照片 ${index + 1}`}
        loading="lazy"
        referrerPolicy="no-referrer"
      />
      <div ref={playerTargetRef} className="entry-live-player" aria-hidden="true" />
    </div>
  )
}
