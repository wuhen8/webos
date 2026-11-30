import { useState, useEffect, useRef, useCallback } from 'react'

export interface DraggableOptions {
  initialPosition?: { x: number; y: number }
  onDragStart?: () => void
  onDragMove?: (x: number, y: number) => void
  onDragEnd?: (x: number, y: number) => void
  bounds?: {
    left: number
    top: number
    right: number
    bottom: number
  }
  grid?: number // 网格吸附大小（像素）
  disabled?: boolean
}

export interface DraggableResult {
  isDragging: boolean
  position: { x: number; y: number }
  handleMouseDown: (e: React.MouseEvent) => void
  handleTouchStart: (e: React.TouchEvent) => void
  setPosition: (pos: { x: number; y: number }) => void
}

const DRAG_THRESHOLD = 4 // 拖拽最小位移阈值，小于该值视为普通点击

/**
 * 通用拖拽 Hook
 * 采用位移阈值触发，避免单击误触拖拽；直接在鼠标按下时同步绑定 window 事件，确保松手即放下。
 */
export function useDraggable(options: DraggableOptions): DraggableResult {
  const {
    initialPosition = { x: 0, y: 0 },
    bounds,
    grid,
    disabled = false,
  } = options

  const [isDragging, setIsDragging] = useState(false)
  const [position, setPosition] = useState(initialPosition)
  const isDraggingRef = useRef(false)
  const optionsRef = useRef(options)
  optionsRef.current = options

  // 当外部初始位置更新且当前未在拖拽时，同步位置
  useEffect(() => {
    if (!isDraggingRef.current) {
      setPosition(initialPosition)
    }
  }, [initialPosition.x, initialPosition.y])

  const applyConstraints = useCallback((x: number, y: number): { x: number; y: number } => {
    let newX = x
    let newY = y

    // 边界限制
    if (bounds) {
      newX = Math.max(bounds.left, Math.min(newX, bounds.right))
      newY = Math.max(bounds.top, Math.min(newY, bounds.bottom))
    }

    // 网格吸附
    if (grid) {
      newX = Math.round(newX / grid) * grid
      newY = Math.round(newY / grid) * grid
    }

    return { x: newX, y: newY }
  }, [bounds, grid])

  const handleMouseDown = useCallback((e: React.MouseEvent) => {
    if (disabled || e.button !== 0) return

    const startClientX = e.clientX
    const startClientY = e.clientY
    const startOffsetX = startClientX - position.x
    const startOffsetY = startClientY - position.y
    let hasMoved = false

    const handleMouseMove = (moveEvent: MouseEvent) => {
      const dx = moveEvent.clientX - startClientX
      const dy = moveEvent.clientY - startClientY
      const dist = Math.hypot(dx, dy)

      // 仅当移动超过位移阈值时才正式激活拖拽态
      if (!hasMoved) {
        if (dist < DRAG_THRESHOLD) return
        hasMoved = true
        isDraggingRef.current = true
        setIsDragging(true)
        document.body.style.cursor = 'move'
        optionsRef.current.onDragStart?.()
      }

      const rawX = moveEvent.clientX - startOffsetX
      const rawY = moveEvent.clientY - startOffsetY
      const constrained = applyConstraints(rawX, rawY)

      setPosition(constrained)
      optionsRef.current.onDragMove?.(constrained.x, constrained.y)
    }

    const handleMouseUp = (upEvent: MouseEvent) => {
      window.removeEventListener('mousemove', handleMouseMove)
      window.removeEventListener('mouseup', handleMouseUp)
      document.body.style.cursor = ''

      if (hasMoved) {
        hasMoved = false
        isDraggingRef.current = false
        setIsDragging(false)

        const rawX = upEvent.clientX - startOffsetX
        const rawY = upEvent.clientY - startOffsetY
        const constrained = applyConstraints(rawX, rawY)

        setPosition(constrained)
        optionsRef.current.onDragEnd?.(constrained.x, constrained.y)
      }
    }

    // 同步在当前交互中注册 window 监听，彻底避免组件重渲染延迟导致漏掉 mouseup
    window.addEventListener('mousemove', handleMouseMove)
    window.addEventListener('mouseup', handleMouseUp)
  }, [disabled, position.x, position.y, applyConstraints])

  const handleTouchStart = useCallback((e: React.TouchEvent) => {
    if (disabled) return
    const touch = e.touches[0]
    const startClientX = touch.clientX
    const startClientY = touch.clientY
    const startOffsetX = startClientX - position.x
    const startOffsetY = startClientY - position.y
    let hasMoved = false

    const handleTouchMove = (moveEvent: TouchEvent) => {
      const curTouch = moveEvent.touches[0]
      const dx = curTouch.clientX - startClientX
      const dy = curTouch.clientY - startClientY
      const dist = Math.hypot(dx, dy)

      if (!hasMoved) {
        if (dist < DRAG_THRESHOLD) return
        hasMoved = true
        isDraggingRef.current = true
        setIsDragging(true)
        optionsRef.current.onDragStart?.()
      }

      moveEvent.preventDefault()
      const rawX = curTouch.clientX - startOffsetX
      const rawY = curTouch.clientY - startOffsetY
      const constrained = applyConstraints(rawX, rawY)

      setPosition(constrained)
      optionsRef.current.onDragMove?.(constrained.x, constrained.y)
    }

    const handleTouchEnd = (endEvent: TouchEvent) => {
      window.removeEventListener('touchmove', handleTouchMove)
      window.removeEventListener('touchend', handleTouchEnd)

      if (hasMoved) {
        hasMoved = false
        isDraggingRef.current = false
        setIsDragging(false)

        const lastTouch = endEvent.changedTouches[0]
        const rawX = lastTouch.clientX - startOffsetX
        const rawY = lastTouch.clientY - startOffsetY
        const constrained = applyConstraints(rawX, rawY)

        setPosition(constrained)
        optionsRef.current.onDragEnd?.(constrained.x, constrained.y)
      }
    }

    window.addEventListener('touchmove', handleTouchMove, { passive: false })
    window.addEventListener('touchend', handleTouchEnd)
  }, [disabled, position.x, position.y, applyConstraints])

  return {
    isDragging,
    position,
    handleMouseDown,
    handleTouchStart,
    setPosition,
  }
}
