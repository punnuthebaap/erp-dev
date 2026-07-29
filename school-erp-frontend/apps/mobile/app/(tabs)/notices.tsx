import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import { api } from '@/lib/api';

/**
 * The notice board as a parent sees it: what they are addressed by, newest
 * first, unread marked.
 *
 * Opening a notice marks it read, which is what feeds the "42 of 180 parents
 * have seen the fee circular" count the office uses before it starts phoning.
 */
export default function NoticesTab() {
  const queryClient = useQueryClient();

  const notices = useQuery({
    queryKey: ['notices'],
    queryFn: () => api.notices.list(),
  });

  const markRead = useMutation({
    mutationFn: (id: string) => api.notices.markRead(id),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ['notices'] });
      void queryClient.invalidateQueries({ queryKey: ['unread-count'] });
    },
  });

  if (notices.isPending) {
    return (
      <View style={{ padding: 32 }}>
        <ActivityIndicator />
      </View>
    );
  }

  const list = notices.data ?? [];

  if (list.length === 0) {
    return (
      <View style={s.empty}>
        <Text style={s.emptyText}>Nothing from the school yet.</Text>
      </View>
    );
  }

  return (
    <ScrollView contentContainerStyle={s.root}>
      {list.map((n) => (
        <Pressable
          key={n.id}
          onPress={() => !n.is_read && markRead.mutate(n.id)}
          style={[s.card, !n.is_read && s.cardUnread]}
        >
          <View style={s.cardHead}>
            <Text style={s.title}>{n.title}</Text>
            {!n.is_read && <View style={s.dot} />}
          </View>
          <Text style={s.category}>{n.category}</Text>
          <Text style={s.body}>{n.body}</Text>
          <Text style={s.date}>
            {n.published_at ? new Date(n.published_at).toLocaleDateString() : ''}
          </Text>
        </Pressable>
      ))}
    </ScrollView>
  );
}

const s = StyleSheet.create({
  root: { padding: 16, gap: 12 },
  card: {
    borderWidth: 1,
    borderColor: '#e4e4e7',
    borderRadius: 12,
    padding: 16,
    gap: 6,
  },
  cardUnread: { borderColor: '#1d4ed8', backgroundColor: '#f5f8ff' },
  cardHead: { flexDirection: 'row', alignItems: 'center', gap: 8 },
  title: { flex: 1, fontSize: 16, fontWeight: '600' },
  dot: { width: 8, height: 8, borderRadius: 4, backgroundColor: '#1d4ed8' },
  category: {
    fontSize: 11,
    textTransform: 'uppercase',
    opacity: 0.5,
    letterSpacing: 0.5,
  },
  body: { fontSize: 14, lineHeight: 20 },
  date: { fontSize: 12, opacity: 0.5 },
  empty: { padding: 32, alignItems: 'center' },
  emptyText: { fontSize: 14, opacity: 0.6 },
});
