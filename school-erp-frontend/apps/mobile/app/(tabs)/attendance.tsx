import { useQuery } from '@tanstack/react-query';
import { useEffect, useMemo, useState } from 'react';
import { ActivityIndicator, Pressable, ScrollView, StyleSheet, Text, View } from 'react-native';
import type { AttendanceStatus } from '@erp/types';
import { api } from '@/lib/api';
import { useSession } from '@/lib/session';

/**
 * Two screens behind one tab, chosen by what the signed-in user is.
 *
 * A teacher gets the register they are about to fill in. A parent gets their
 * child's month. Routing on capability rather than on role means a school that
 * clones the teacher role and renames it still lands on the right screen.
 */
export default function AttendanceTab() {
  const { can } = useSession();
  return can('attendance.mark') ? <TeacherRegister /> : <ChildAttendance />;
}

// ─── teacher ─────────────────────────────────────────────────────────────────

function TeacherRegister() {
  const [sectionId, setSectionId] = useState('');

  const classes = useQuery({
    queryKey: ['classes'],
    queryFn: () => api.academics.listClasses(),
  });

  const sections = useMemo(
    () =>
      (classes.data ?? []).flatMap((c) =>
        (c.sections ?? []).map((s) => ({
          id: s.id,
          label: `${c.name}-${s.name}`,
        })),
      ),
    [classes.data],
  );

  useEffect(() => {
    if (!sectionId && sections[0]) setSectionId(sections[0].id);
  }, [sections, sectionId]);

  const roster = useQuery({
    queryKey: ['roster', sectionId],
    queryFn: () => api.attendance.roster(sectionId),
    enabled: !!sectionId,
  });

  if (classes.isPending) return <Loading />;
  if (sections.length === 0) {
    return <Empty text="No sections are assigned to you yet." />;
  }

  return (
    <ScrollView contentContainerStyle={s.root}>
      <View style={s.chips}>
        {sections.map((sec) => (
          <Pressable
            key={sec.id}
            onPress={() => setSectionId(sec.id)}
            style={[s.chip, sectionId === sec.id && s.chipActive]}
          >
            <Text style={sectionId === sec.id ? s.chipTextActive : s.chipText}>{sec.label}</Text>
          </Pressable>
        ))}
      </View>

      {roster.isPending && <Loading />}
      {roster.isError && <Text style={s.error}>{roster.error.message}</Text>}

      {roster.data && (
        <>
          <Text style={s.summary}>
            {roster.data.marked} of {roster.data.total} marked · {roster.data.date}
          </Text>
          {roster.data.is_closed && (
            <Text style={s.warn}>School is closed today ({roster.data.closed_for}).</Text>
          )}

          {roster.data.students.map((st) => (
            <View key={st.enrollment_id} style={s.row}>
              <Text style={s.roll}>{st.roll_no ?? '—'}</Text>
              <Text style={s.name}>{st.name}</Text>
              <Text style={[s.status, statusStyle(st.status)]}>
                {st.status ? st.status.replace('_', ' ') : 'not marked'}
              </Text>
            </View>
          ))}

          {/*
            Marking from the phone lands with the offline queue: a teacher in a
            corridor with one bar must not lose a register to a failed POST, and
            a write path that only works on good wifi is worse than none.
          */}
          <Text style={s.footnote}>
            Marking from the phone arrives with offline support. Use the web app meanwhile — this
            view is live.
          </Text>
        </>
      )}
    </ScrollView>
  );
}

// ─── parent and student ──────────────────────────────────────────────────────

function ChildAttendance() {
  const { user } = useSession();

  // A parent's own children come back from the students list, which the server
  // already narrows to 'own' scope. No separate "my children" endpoint is needed
  // and adding one would be a second place for that scope to drift.
  const children = useQuery({
    queryKey: ['my-children'],
    queryFn: () => api.students.list({ per_page: 10 }),
  });

  const [studentId, setStudentId] = useState('');
  const list = children.data?.data ?? [];

  useEffect(() => {
    if (!studentId && list[0]) setStudentId(list[0].id);
  }, [list, studentId]);

  const att = useQuery({
    queryKey: ['child-attendance', studentId],
    queryFn: () => api.attendance.student(studentId),
    enabled: !!studentId,
  });

  if (children.isPending) return <Loading />;
  if (list.length === 0) {
    return (
      <Empty
        text={
          user?.role_key === 'parent'
            ? 'No children are linked to this login yet. Ask the school office to link them.'
            : 'You are not enrolled in the current session.'
        }
      />
    );
  }

  return (
    <ScrollView contentContainerStyle={s.root}>
      {list.length > 1 && (
        <View style={s.chips}>
          {list.map((c) => (
            <Pressable
              key={c.id}
              onPress={() => setStudentId(c.id)}
              style={[s.chip, studentId === c.id && s.chipActive]}
            >
              <Text style={studentId === c.id ? s.chipTextActive : s.chipText}>{c.first_name}</Text>
            </Pressable>
          ))}
        </View>
      )}

      {att.isPending && <Loading />}
      {att.isError && <Text style={s.error}>{att.error.message}</Text>}

      {att.data && (
        <>
          <View style={s.hero}>
            <Text style={s.heroValue}>{att.data.percentage}%</Text>
            <Text style={s.heroLabel}>
              {att.data.present} present of {att.data.working_days} working days
            </Text>
          </View>

          <View style={s.statRow}>
            <Stat label="Absent" value={att.data.absent} />
            <Stat label="Late" value={att.data.late} />
            <Stat label="Leave" value={att.data.leave} />
          </View>

          {att.data.days.length === 0 ? (
            <Text style={s.footnote}>No attendance recorded this month yet.</Text>
          ) : (
            att.data.days.map((d) => (
              <View key={`${d.date}-${d.period}`} style={s.row}>
                <Text style={s.roll}>{d.date.slice(8)}</Text>
                <Text style={s.name}>
                  {new Date(d.date).toLocaleDateString(undefined, {
                    weekday: 'short',
                    month: 'short',
                  })}
                </Text>
                <Text style={[s.status, statusStyle(d.status)]}>{d.status.replace('_', ' ')}</Text>
              </View>
            ))
          )}
        </>
      )}
    </ScrollView>
  );
}

// ─── bits ────────────────────────────────────────────────────────────────────

function Loading() {
  return (
    <View style={{ padding: 32 }}>
      <ActivityIndicator />
    </View>
  );
}

function Empty({ text }: { text: string }) {
  return (
    <View style={s.empty}>
      <Text style={s.emptyText}>{text}</Text>
    </View>
  );
}

function Stat({ label, value }: { label: string; value: number }) {
  return (
    <View style={s.stat}>
      <Text style={s.statValue}>{value}</Text>
      <Text style={s.statLabel}>{label}</Text>
    </View>
  );
}

function statusStyle(status: AttendanceStatus | null) {
  if (status === 'present') return { color: '#059669' };
  if (status === 'absent') return { color: '#dc2626' };
  if (status === null) return { color: '#a1a1aa' };
  return { color: '#d97706' };
}

const s = StyleSheet.create({
  root: { padding: 16, gap: 8 },
  chips: { flexDirection: 'row', flexWrap: 'wrap', gap: 8, marginBottom: 8 },
  chip: {
    borderWidth: 1,
    borderColor: '#e4e4e7',
    borderRadius: 999,
    paddingHorizontal: 14,
    paddingVertical: 7,
  },
  chipActive: { backgroundColor: '#1d4ed8', borderColor: '#1d4ed8' },
  chipText: { fontSize: 13 },
  chipTextActive: { fontSize: 13, color: '#fff', fontWeight: '600' },
  summary: { fontSize: 13, opacity: 0.6, marginBottom: 4 },
  warn: { fontSize: 13, color: '#d97706', marginBottom: 8 },
  row: {
    flexDirection: 'row',
    alignItems: 'center',
    gap: 12,
    paddingVertical: 12,
    borderBottomWidth: 1,
    borderBottomColor: '#f4f4f5',
  },
  roll: { width: 28, fontSize: 12, opacity: 0.5 },
  name: { flex: 1, fontSize: 15 },
  status: { fontSize: 13, textTransform: 'capitalize', fontWeight: '500' },
  hero: { alignItems: 'center', paddingVertical: 24 },
  heroValue: { fontSize: 44, fontWeight: '700', color: '#1d4ed8' },
  heroLabel: { fontSize: 13, opacity: 0.6, marginTop: 4 },
  statRow: { flexDirection: 'row', gap: 12, marginBottom: 12 },
  stat: {
    flex: 1,
    borderWidth: 1,
    borderColor: '#e4e4e7',
    borderRadius: 12,
    padding: 12,
    alignItems: 'center',
  },
  statValue: { fontSize: 20, fontWeight: '600' },
  statLabel: { fontSize: 12, opacity: 0.6 },
  empty: { padding: 32, alignItems: 'center' },
  emptyText: { fontSize: 14, opacity: 0.6, textAlign: 'center' },
  error: { color: '#dc2626', fontSize: 13 },
  footnote: { fontSize: 12, opacity: 0.5, marginTop: 16, lineHeight: 18 },
});
