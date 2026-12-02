/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { createFileRoute, Outlet, useMatches } from '@tanstack/react-router'

import { AuthSplitLayout } from '@/features/auth/auth-split-layout'

const SPLIT_AUTH_PATHS = new Set([
  '/sign-in',
  '/sign-up',
  '/forgot-password',
  '/reset',
  '/user/reset',
])

function AuthGroupLayout() {
  const pathname = useMatches({
    // Keep the outgoing form inside its layout while the next route loads.
    select: (matches) => matches.at(-1)?.pathname ?? '',
  })

  if (!SPLIT_AUTH_PATHS.has(pathname)) {
    return <Outlet />
  }

  return (
    <AuthSplitLayout pathname={pathname}>
      <Outlet />
    </AuthSplitLayout>
  )
}

export const Route = createFileRoute('/(auth)')({
  component: AuthGroupLayout,
})
