import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { MutationCache, QueryCache, QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { GridKitProvider } from '@loykin/gridkit'
import App from './App'
import { gridkitAdapter } from '@/shared/gridkitAdapter'
import { refetchAccessOnDenied } from '@/features/projects/staleAccess'
import './index.css'

const queryClient: QueryClient = new QueryClient({
  // A 403/404 means the UI's view of access is stale: refetch its sources.
  queryCache: new QueryCache({ onError: error => refetchAccessOnDenied(queryClient, error) }),
  mutationCache: new MutationCache({ onError: error => refetchAccessOnDenied(queryClient, error) }),
  defaultOptions: {
    queries: {
      staleTime: 0,
      retry: 1,
    },
  },
})

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <GridKitProvider adapter={gridkitAdapter}>
        <App />
      </GridKitProvider>
    </QueryClientProvider>
  </StrictMode>,
)
