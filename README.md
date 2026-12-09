# Chaos CLI — rundy OpenCode

Natywny rdzeń CLI uruchamiający niezależne rundy OpenCode na Windowsie i Linuksie.
Obsługuje uruchamianie, sprawdzanie stanu, oczekiwanie na pierwszy wynik, limity czasu,
anulowanie konkretnej rundy i kontynuację sesji. Polecenia skilla orkiestratora obsługują
równoległe rundy w osobnych worktree oraz pytania eksploracyjne.

Mechanizmy weryfikacji, review i integracji pozostają w istniejącym przepływie orkiestratora.
Profile SSH nie są zaimplementowane. Uruchomienie na zdalnym hoście korzysta z OpenSSH.

Wymagania obejmują Go 1.22 lub nowsze do kompilacji, skonfigurowane OpenCode do uruchamiania
workerów oraz Git do obsługi worktree. Prototyp korzysta ze wspólnej konfiguracji i bazy OpenCode.

## Układ kodu

- Katalog główny zawiera CLI, stan jobów i obsługę rund (`round_*.go`). Testy leżą obok kodu.
- `internal/platform` zawiera obsługę procesów i błędów plików specyficzną dla Windowsa i Linuksa.

## Kompilacja lokalna

Na Windowsie:

```powershell
go build -o chaos.exe .
```

Na Linuksie:

```sh
go build -o chaos .
```

Jeśli masz działający Docker, ale nie masz Go, możesz zbudować obie binarki bez instalowania
Go lokalnie (Docker jest użyty tylko do kompilacji):

```text
docker build --output type=local,dest=./bin .
```

Build najpierw uruchamia testy Go na Linuksie. Powinny powstać `bin/chaos.exe` i `bin/chaos`.
Pierwszy build wymaga dostępu do obrazu
`golang:1.24-bookworm`. Samo CLI ani uruchamianie workerów nie wymaga Dockera.

Nie wymaga pobierania zależności Go. Odpowiednią binarkę trzeba zbudować na każdą platformę.
Na Windowsie runner uruchamia OpenCode bez okna konsoli (`CREATE_NO_WINDOW`), z wyjściem
przekierowanym do logów rundy. Wskaż rzeczywisty `opencode.exe`, nie npm-owy plik `opencode.cmd`. Przykładowa
lokalizacja przy instalacji npm: `$env:APPDATA\npm\node_modules\@opencode\cli\bin\opencode.exe`.

## Rundy ze skilla orkiestratora

Użyj [skilla opencode-delegate](skills/opencode-delegate/SKILL.md) z tego checkoutu. Jeżeli
instalujesz sam folder skilla w katalogu klienta, zachowaj checkout jako źródło jego skryptów,
szablonów i profili. Skrypty są w `orchestration/scripts/`, a profile w `agents/opencode/`.
Do uruchomienia workflow potrzebujesz aktualnej binarki Chaos, Gita, OpenCode i Bash z GNU
coreutils (w tym `timeout` i `sha256sum`). Na Windowsie użyj Git Bash do skryptów, dodaj jego
narzędzia do `PATH` workera i skonfiguruj `OPENCODE_BIN` na plik `opencode.exe`.

1. Ustaw `CHAOS_TOOLS` na bezwzględną ścieżkę do `orchestration/` w tym checkoutcie oraz
   `ORCH_DATA` na oddzielny katalog danych.
2. W `$ORCH_DATA/specs/<projekt>/common/project.env` ustaw `ROOT` na bezwzględną ścieżkę
   katalogu z repozytoriami. `--repo demo` oznacza `$ROOT/demo`. Na Windowsie używaj ścieżek
   z ukośnikami, np. `ROOT="C:/work/checkouts"`. Domyślną gałąź `main` zmienisz przez `BASE_REF`.
3. Przygotuj `specs/<projekt>/<task>.v1.md` oraz `specs/<projekt>/common/test-<repo>.sh`
   w katalogu danych. Użyj [szablonu specyfikacji](orchestration/templates/spec.md)
   i [szablonu bramki](orchestration/templates/gate.sh). Pytania dla explorera umieszczaj
   w `specs/<projekt>/q/<qid>.md`.

```bash
chaos round launch --project demo --repo app --task first --round 1
chaos round wait-any --project demo --timeout 40m
bash "$CHAOS_TOOLS/scripts/filter.sh" demo first app
```

`wait-any` czeka lokalnie i finalizuje jeden wynik. `round explore` pracuje w odłączonym
worktree, a `round kill-round` zatrzymuje wybraną rundę zadania lub pytanie.
Skrypty bramek, filtra, zapisu werdyktu i integracji są edytowalne bez przebudowy CLI.
Dane projektu, w tym konfigurację, specyfikacje i logi rund, trzymaj w `ORCH_DATA`.

## Pierwsza runda na hoście wykonującym

Wykonuj komendy z katalogu projektu. Utwórz plik `prompt.txt` z krótką prośbą, np. „Napisz OK”.
Użyj osobnego, przygotowanego katalogu roboczego i działającego modelu OpenCode.

Windows:

```powershell
Set-Content -Encoding utf8 prompt.txt 'Odpowiedz tylko OK.'
./chaos.exe start --state ./probe-state --dir . --prompt-file ./prompt.txt --opencode "$env:APPDATA\npm\node_modules\@opencode\cli\bin\opencode.exe" --model 'opencode-go/deepseek-v4.1-flash#high'
```

Linux:

```sh
printf 'Odpowiedz tylko OK.\n' > prompt.txt
./chaos start --state ./probe-state --dir . --prompt-file ./prompt.txt --model 'opencode-go/deepseek-v4.1-flash#high'
```

Polecenie zwróci JSON z `id`. Wstaw to ID do poniższych poleceń, zastępując `<ID>`:

```text
chaos status --state ./probe-state --id <ID>
chaos wait --state ./probe-state --id <ID> --timeout 10m
chaos status --state ./probe-state
```

Na jednego z kilku workerów w tym samym katalogu stanu możesz czekać przez
`chaos wait-any --state ./probe-state --id <ID1>,<ID2> --timeout 10m`. Jeśli kilka rund już się
zakończyło, wraca ta z najwcześniejszym `finished_at`; przy remisie decyduje ID.

Na Windowsie użyj `./chaos.exe`; na Linuksie `./chaos`. `wait` odpytuje lokalny stan co 200 ms.
`start --round-timeout 1h` ustawia limit wykonania OpenCode niezależny od oczekiwania.
Po upływie limitu Chaos wysyła sygnał do grupy procesu na Linuksie lub uruchamia systemowe
`taskkill /t /f` na Windowsie. Potwierdzone zakończenie daje `failed` z `exit_code: 124`.
Jeśli zakończenia nie da się potwierdzić, wynik to `unknown` i trzeba sprawdzić procesy przed
ponowieniem. Dotyczy to zwykłych potomków pozostających w grupie lub drzewie procesu.
Timeout `wait` nie zatrzymuje rundy. Po zakończeniu wynik jest w `probe-state/<ID>/result.json`,
stan przejścia i PID runnera w `state.json`, strumień OpenCode w `opencode.jsonl`, błędy w
`opencode.stderr`, a ewentualny błąd procesu rundy w `runner.log`. Wynik zawiera ostatni
top-level `sessionID` znaleziony w strumieniu, gotowy do przekazania w następnym `--session`.
`status --state <katalog>` bez `--id` wyświetla wszystkie rozpoznane rundy z ich ID, stanem,
tytułem, agentem, ścieżką worktree (`--dir`) i kluczem.
Kod zakończenia 0 oznacza poprawne zakończenie procesu, nie poprawność pracy modelu.

Pliki JSON są zapisywane przez plik tymczasowy w tym samym katalogu, `Sync` i `Rename`.
To ogranicza ryzyko niepełnego zapisu; biblioteka Go nie gwarantuje atomowej podmiany pliku na
wszystkich systemach plików i platformach. `status`/`wait` nie fabrykują trwałego wyniku. Stan
`lost` jest zwracany tylko po potwierdzeniu, że runner o zapisanej tożsamości PID zakończył się;
brak stanu, brak tożsamości procesu lub brak uprawnień daje `unknown`. Dla PID zapisywany jest
czas utworzenia procesu (na Linuksie również boot ID), by ograniczyć ryzyko ponownego użycia PID.
Stare rundy bez `state.json` pozostają `unknown`. Stan `pending` bez runnera po 30 sekundach
zwraca `unknown`; CLI nie może dowieść, czy proces został przerwany przed startem.

## Zatrzymanie wybranej rundy

`chaos kill --state ./probe-state --id <ID> --timeout 30s` zleca istniejącemu runnerowi
zakończenie konkretnego joba. Podaj ID Chaos, czyli jedno uruchomienie workera. Sesja
OpenCode pozostaje zapisana i może posłużyć do kolejnej rundy. Potwierdzenie ma stan
`cancelled` i kod 130. Ponowienie dla już anulowanego joba zwraca ten sam wynik.
Jeśli upłynie czas oczekiwania na potwierdzenie, sprawdź status lub ponów `kill`.
Polecenie odmawia dla jobów starszego runnera, który nie obsługuje anulowania.

## Format dla skryptów

`start --format id` wypisuje jeden identyfikator joba. `status --id <ID> --format fields`,
`wait --format fields` i `wait-any --format fields` wypisują jeden rekord: ID, stan i całkowity
kod wyjścia oddzielone tabulatorami. Dla statusu nieterminalnego kod jest wartością zastępczą
i należy interpretować stan. Błąd zwraca kod procesu różny od zera. Domyślne wyjście pozostaje JSON.

## Kontynuacja i równoległość

`sessionID` jest również polem wyniku. Przy kolejnym `start` dodaj `--session <sessionID>` oraz
nowy plik promptu. Sprawdź, czy OpenCode pamięta wcześniejszą wiadomość. `--agent` i `--title`
przekazywane są do `opencode run`. Równoległe próby wykonuj w osobnych katalogach roboczych i
z różnymi sesjami. CLI nie blokuje równoczesnych rund tej samej sesji.

Opcjonalny `--key <wartość>` rezerwuje powtórzenie z dokładnie tym samym katalogiem, promptem,
agentem, tytułem, modelem, sesją i ścieżką OpenCode. Kolejny start z tym kluczem zwraca ten sam
ID, a różne parametry dają błąd. Rezerwacja jest plikiem z wyłącznym utworzeniem, więc równoległy
start nie tworzy drugiego joba. Awaria pomiędzy zapisem rezerwacji i uruchomieniem runnera może
zostawić niekompletną rezerwację; CLI zwraca dla niej `unknown` lub jawny błąd rezerwacji zamiast
uruchomić drugą rundę.

## Odłączenie SSH

Zainstaluj/zbuduj tę samą aplikację na serwerze i użyj istniejącego OpenSSH. Zdalnie uruchom
`chaos start` z bezwzględnymi ścieżkami dostępnymi na serwerze, zapisz zwrócone ID, a potem
zamknij połączenie SSH. Po odczekaniu połącz się ponownie i sprawdź `status` oraz logi.
To rzeczywisty test odłączenia: nie należy zakładać jego wyniku, szczególnie na Windowsie.
W tej wersji zdalną komendę SSH uruchamia się bezpośrednio; profile i lokalny wrapper SSH
nie są jeszcze zaimplementowane.

Pliki stanu zawierają treść promptu i wyjście OpenCode. Umieść je w prywatnym katalogu,
nie dodawaj do Git i nie umieszczaj w promptach sekretów. Po próbach usuń dane świadomie.

## Wyniki weryfikacji 2026-12-08

- Docker z Go 1.24 uruchomił testy i skompilował binarki dla Windows amd64 i Linux amd64.
- Na Windows nowa binarka uruchomiła dwie równoległe rundy OpenCode 2.4.4 w osobnych katalogach testowych. `wait-any` zwrócił wcześniej zakończoną rundę, a kontynuacja pierwszej sesji poprawnie odtworzyła tekst z poprzedniej wiadomości.
- Na Windows sprawdzono dwa jednoczesne wywołania z tym samym `--key`, ponowienie z identycznym promptem i odmowę dla zmienionego promptu. Użyto brakującego pliku OpenCode jako kontrolowanego błędu.
- Testy wykonano w zwykłych katalogach. Pełna fala w worktree, rzeczywisty Debian i przerwanie połączenia SSH pozostają do sprawdzenia.
