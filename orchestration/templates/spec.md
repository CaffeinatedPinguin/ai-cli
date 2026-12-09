# <task_id> v<N>  (repo: <repo>)

## Cel
<1-3 zdania, efekt sprawdzalny testem>

## Kontekst
Przeczytaj najpierw `.task/context.md` (kontrakty i fakty o środowisku).
<wycinek planu; odpowiedzi explorerów: plik:linie + co tam jest; pliki referencyjne w .task/ref/>

## Pliki dozwolone (globy; jedna linia "- " = glob albo globy po przecinku; filter.sh to parsuje)
- src/foo/**

## Pliki zakazane
<!-- speclint.sh rejects a forbidden glob that matches an allowed path; to carve out a narrow
     exception, allow the wide glob and forbid the narrow one (e.g. allow src/**, forbid src/vendor/**). -->
- .task/**, .opencode/**, secrets/**, *.sops.*, *.env, CI, lockfile, configi lint/test
- <pliki należące do innych zadań tej fali>

## Ścieżki wysokiego ryzyka (orkiestrator czyta ich diff)
- <np. obsługa sekretów, deploy, uprawnienia plików, usuwanie danych>

## Kryteria akceptacji
- [ ] <sprawdzalne kryterium>
- [ ] Test zachowania: <co ma zostać wykonane na danych testowych i jaki ma być wynik>

## Komenda testowa
W trakcie pracy TYLKO `timeout <TEST_TIMEOUT> bash .task/test.sh fast` (tanie sprawdzenia, testy
celowane i styl); pełna bramka `timeout <TEST_TIMEOUT> bash .task/test.sh` (wypisuje `ALL-OK` tylko
gdy wszystko przeszło) najwyżej 2 razy: pierwszy raz na końcu, po wszystkich zmianach, drugi tylko
po poprawkach po czerwonym końcowym biegu. Nie używaj pełnej bramki do iteracji ani do stylu.

## Testy celowane (tryb fast; jedna linia "- " = klasa testowa albo plik testu)
- <np. FeatureControllerTest>
- <np. src/feature/Feature.test.ts>

## Limity czasu
- cały zestaw: <TEST_TIMEOUT> s; pojedynczy test: <np. 120> s; runda: 3600 s (`ROUND_TIMEOUT` w `project.env`; podnoś tylko po decyzji)
- ŻADNEGO uruchomienia testów bez `timeout`. Bez trybów watch i interaktywnych.

## Styl / ograniczenia
- bez nowych zależności (chyba że wymienione); szacowany diff logiki: <N> linii (>300 = podziel zadanie)
- sekrety: tylko nazwy zmiennych i ścieżki; nigdy wartości, nigdy odszyfrowanie
- nie zmieniaj istniejących testów, żeby przeszły; jeśli to konieczne, uzasadnij w raporcie
  i dodaj test regresyjny

## Raport
Zapisz szkic `.task/report.md` po pierwszym zielonym fast i aktualizuj po każdej fazie; na końcu
(max 15 linii): co zmieniono, czego nie zrobiono, ryzyka, co sprawdza test zachowania.
