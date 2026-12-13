#!/bin/bash
# Test patterns for T3-T5: colors, attributes, wide chars, OSC 8, mouse, bracketed paste.
printf '\e[2J\e[H'
echo "== 16 colors"; for i in {0..7}; do printf '\e[4%dm  \e[0m' $i; done; for i in {0..7}; do printf '\e[10%dm  \e[0m' $i; done; echo
echo "== 256 colors"; for i in {16..51}; do printf '\e[48;5;%dm \e[0m' $i; done; for i in {232..255}; do printf '\e[48;5;%dm \e[0m' $i; done; echo
echo "== truecolor gradient"; for i in $(seq 0 4 255); do printf '\e[48;2;%d;%d;%dm \e[0m' $i $((255-i)) 128; done; echo
printf '\e[38;2;255;100;0mtruecolor fg orange\e[0m \e[38;5;201m256 fg pink\e[0m\n'
echo "== attributes"
printf '\e[1mbold\e[0m \e[2mdim\e[0m \e[3mitalic\e[0m \e[4munderline\e[0m \e[7mreverse\e[0m \e[9mstrike\e[0m \e[1;3;4mbold-italic-ul\e[0m \e[21mdbl-ul\e[0m \e[4:3mcurly\e[0m \e[58;2;255;0;0m\e[4mcolored-ul\e[0m\n'
echo "== wide chars (ruler of 10 cols then CJK; | should align at col 21)"
echo "0123456789|0123456789|"
echo "日本語テキスト|"
echo "ＡＢＣ全角ＸＹ|"
echo "한국어 中文 |"
echo "emoji: 😀🎉🚀 | ZWJ 👨‍👩‍👧 | flag 🇵🇱 | combining é é"
echo "ab|"
echo "== OSC 8"
printf '\e]8;;https://example.com\e\\OSC8-link-text\e]8;;\e\\ after\n'
echo "== box drawing / powerline"
printf '┌──┬──┐\n│  │  │\n└──┴──┘  \n'
