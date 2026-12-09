# Review <task_id> r<N>

Model: <model> / <variant>   Sesja: <session_id>   BASE: <sha>

## Filtr (filter.sh)
`FILTER: pass | fail: <powody>`

## Ocena (tylko po pass)
- Kryteria akceptacji (każde z dowodem: test / plik:linia):
- Test zachowania istnieje i sprawdza wynik, nie tekst:
- Edge case'y (puste/duże wejścia, I/O, ścieżki Windows, check/dry-run, pierwszy run vs kolejny):
- Hardcode pod test / zmiany poza zakresem:
- Przeczytane hunki (ścieżki wysokiego ryzyka):

## Werdykt: PRZYJĘTE | POPRAWKI | ODRZUCONE
`accepted` tylko bez poprawek orkiestratora.

## Feedback dla workera (.task/feedback.r<N+1>.md)
1. `<plik>:<linia>` — OBJAW: … / PRZYCZYNA: … / NAPRAWA: … / WERYFIKACJA: …

## Poprawki orkiestratora (dozwolone po 2 nieudanych rundach albo dla sekretów)
- <commit> — co i dlaczego worker nie dał rady
