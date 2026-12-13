import { afterEach, describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { SidebarBrand } from './brand-logo'

const BRAND = {
  name: 'Example Co',
  logoUrl: '/brand/logo/wide',
  iconUrl: '/brand/logo/icon',
  markUrl: '/brand/logo/mark',
  markDarkUrl: '/brand/logo/markdark',
  light: null,
  dark: null,
}

afterEach(() => {
  delete window.eigenpostBrand
})

/** The light and dark marks in the page, and the mode each shows in. */
function marks(container: HTMLElement) {
  return [...container.querySelectorAll('img')].map((img) => ({
    src: img.getAttribute('src'),
    darkOnly: img.closest('.dark\\:flex') !== null,
  }))
}

describe('SidebarBrand', () => {
  it.each([true, false])('shows the mark, never the icon or wide logo (collapsed: %s)', (collapsed) => {
    window.eigenpostBrand = BRAND
    const { container } = render(<SidebarBrand collapsed={collapsed} />)
    expect(marks(container)).toEqual([
      { src: '/brand/logo/mark', darkOnly: false },
      { src: '/brand/logo/markdark', darkOnly: true },
    ])
    // The size is the same in both states.
    container.querySelectorAll('img').forEach((img) => expect(img).toHaveClass('size-6'))
  })

  it('names the brand beside the mark only when expanded', () => {
    window.eigenpostBrand = BRAND
    const { rerender } = render(<SidebarBrand collapsed />)
    expect(screen.getByRole('img', { name: 'Example Co' })).toBeInTheDocument()
    expect(screen.queryByText('Example Co')).toBeNull()
    rerender(<SidebarBrand collapsed={false} />)
    expect(screen.getByText('Example Co')).toBeInTheDocument()
  })

  it('shows the first letter when the brand has no mark', () => {
    window.eigenpostBrand = { name: 'Example Co', light: null, dark: null }
    const { container } = render(<SidebarBrand collapsed />)
    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByRole('img', { name: 'Example Co' })).toHaveTextContent('E')
  })
})
