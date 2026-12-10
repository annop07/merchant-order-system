import { Navigate, Route, Routes } from 'react-router-dom'

import { useAuth } from './auth/context'
import { Layout } from './components/Layout'
import { BoardPage } from './pages/BoardPage'
import { EventsPage } from './pages/EventsPage'
import { HistoryPage } from './pages/HistoryPage'
import { LoginPage } from './pages/LoginPage'
import { ProductsPage } from './pages/ProductsPage'
import { SimulatorPage } from './pages/SimulatorPage'

export default function App() {
  const { merchant, checking } = useAuth()

  if (checking) {
    return (
      <div className="grid min-h-dvh place-items-center">
        <p className="eyebrow animate-pulse">Connecting to the pass…</p>
      </div>
    )
  }
  if (!merchant) return <LoginPage />

  return (
    <Routes>
      <Route element={<Layout />}>
        <Route index element={<BoardPage />} />
        <Route path="products" element={<ProductsPage />} />
        <Route path="history" element={<HistoryPage />} />
        <Route path="events" element={<EventsPage />} />
        <Route path="simulator" element={<SimulatorPage />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}
