import { Redirect, Tabs } from 'expo-router';
import { ActivityIndicator, View } from 'react-native';
import { useSession } from '@/lib/session';

/**
 * The single role-aware app from the Phase 2 decision: one binary, one store
 * listing, and the tab set assembled from the signed-in user's role. A parent and
 * a teacher install the same APK and never see each other's navigation.
 *
 * R2 fills these out — Attendance, Homework, Fees, Notices — each tab declaring
 * the roles it serves in one place instead of four separate apps.
 */
const TABS_BY_ROLE: Record<string, string[]> = {
  parent: ['index', 'attendance', 'fees', 'notices'],
  student: ['index', 'attendance', 'homework', 'notices'],
  teacher: ['index', 'attendance', 'homework', 'notices'],
  admin: ['index', 'notices'],
  super_admin: ['index', 'notices'],
};

export default function TabsLayout() {
  const { status, user } = useSession();

  if (status === 'loading') {
    return (
      <View style={{ flex: 1, justifyContent: 'center' }}>
        <ActivityIndicator />
      </View>
    );
  }
  if (status === 'anonymous' || !user) return <Redirect href="/login" />;

  const allowed = TABS_BY_ROLE[user.role_key] ?? ['index'];

  return (
    <Tabs screenOptions={{ tabBarActiveTintColor: '#1d4ed8' }}>
      <Tabs.Screen
        name="index"
        options={{ title: 'Home', href: allowed.includes('index') ? undefined : null }}
      />
    </Tabs>
  );
}
