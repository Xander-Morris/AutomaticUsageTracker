import React from 'react'
import ReactDOM from 'react-dom/client'
import App from './App'
import './index.css'

// The shadcn components switch palettes on the `dark` class, so keep it in step
// with the operating system, including changes made while the app is open.
const darkMode = window.matchMedia('(prefers-color-scheme: dark)')
const applyTheme = () => document.documentElement.classList.toggle('dark', darkMode.matches)
applyTheme()
darkMode.addEventListener('change', applyTheme)

ReactDOM.createRoot(document.getElementById('root') as HTMLElement).render(
  <React.StrictMode>
    <App />
  </React.StrictMode>,
)
