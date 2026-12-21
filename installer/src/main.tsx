import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import './index.css'
import { DirectionProvider } from '@base-ui/react/direction-provider'
import { applyDocumentLanguage, chooseLanguage, directionOf } from '@eigenpost/i18n/document-language'
import { getLanguage, setLanguage } from '@/i18n'
import { App } from './App.tsx'

function render() {
  const language = getLanguage()
  applyDocumentLanguage(language)
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <DirectionProvider direction={directionOf(language)}>
        <App />
      </DirectionProvider>
    </StrictMode>,
  )
}

// The browser's language before the first render; if it can't load, English.
const initial = chooseLanguage(null)
setLanguage(initial).then(render, (err: unknown) => {
  console.error(`Couldn't load ${initial}; starting in English`, err)
  render()
})
