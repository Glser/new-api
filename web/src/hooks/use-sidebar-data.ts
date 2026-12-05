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
import {
  Activity,
  Box,
  BrainCircuit,
  ClipboardList,
  CreditCard,
  FileText,
  FlaskConical,
  HeartPulse,
  Key,
  LayoutDashboard,
  ListTodo,
  MessageSquare,
  Palette,
  PlugZap,
  Radio,
  Settings,
  Ticket,
  User,
  Users,
  Wallet,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { getSystemSettingsNavItems } from '@/components/layout/config/system-settings.config'
import { getCreativeWorkbenchLink } from '@/components/layout/lib/url-utils'
import type { SidebarData } from '@/components/layout/types'
import { useIsAdmin } from '@/hooks/use-admin'
import { useStatus } from '@/hooks/use-status'
import { ROLE } from '@/lib/roles'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(): SidebarData {
  const { t } = useTranslation()
  const isAdmin = useIsAdmin()
  const { status } = useStatus()
  const workbench = getCreativeWorkbenchLink(status?.studio_url)
  const systemSettingsItems = getSystemSettingsNavItems(t)

  return {
    navGroups: [
      {
        id: 'creative',
        title: t('Creation'),
        items: [
          {
            title: t('Creative workbench'),
            url: workbench.to,
            externalHref: workbench.href,
            configUrls: ['/dashboard/overview'],
            icon: Palette,
            isNew: true,
          },
        ],
      },
      {
        id: 'chat',
        title: t('Chat'),
        items: [
          {
            title: t('Playground'),
            url: '/playground',
            icon: FlaskConical,
          },
          {
            title: t('Chat'),
            icon: MessageSquare,
            type: 'chat-presets',
          },
        ],
      },
      {
        id: 'general',
        title: t('General'),
        items: [
          {
            title: t('Console'),
            url: '/dashboard/overview',
            icon: LayoutDashboard,
          },
          ...(isAdmin
            ? [
                {
                  title: t('Dashboard'),
                  url: '/dashboard/models',
                  icon: Activity,
                },
              ]
            : []),
          {
            title: t('Model Square'),
            url: '/pricing',
            configUrls: ['/dashboard/overview'],
            icon: BrainCircuit,
          },
          // Readable by every signed-in user; only administrators get the
          // configuration controls inside the page.
          {
            title: t('Channel Status'),
            url: '/group-iq',
            icon: HeartPulse,
            isNew: true,
          },
          {
            title: t('API Keys'),
            url: '/keys',
            icon: Key,
          },
          {
            title: t('Usage Logs'),
            url: '/usage-logs/common',
            icon: FileText,
          },
          ...(isAdmin
            ? [
                {
                  title: t('Audit Logs'),
                  url: '/usage-logs/audit',
                  icon: ClipboardList,
                },
              ]
            : []),
          {
            title: t('Task Logs'),
            url: '/usage-logs/task',
            activeUrls: ['/usage-logs/drawing'],
            configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
            icon: ListTodo,
          },
        ],
      },
      {
        id: 'personal',
        title: t('Personal'),
        items: [
          {
            title: t('Wallet'),
            url: '/wallet',
            icon: Wallet,
          },
          {
            title: t('Profile'),
            url: '/profile',
            configUrls: ['/profile', '/security'],
            icon: User,
          },
        ],
      },
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
          },
          {
            title: t('Topology'),
            url: '/topology',
            icon: Workflow,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          {
            title: t('Task Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Settings'),
            icon: Settings,
            items: systemSettingsItems,
            requiredRole: ROLE.SUPER_ADMIN,
          },
        ],
      },
    ],
  }
}
