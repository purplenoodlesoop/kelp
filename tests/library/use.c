/* Calls the libraries as a C program does (tests/library_test.go). */
#include <stdio.h>
#include <stdlib.h>

#include "early/early.h"
#include "filter/filter.h"

static void show(const char *what, char *text) {
  printf("%s: %s\n", what, text ? text : "NULL");
  free(text);
}

int main(void) {
  char *error;
  printf("%d %d\n", wgSetNetwork("192.168"), wgSetNetwork("nowhere"));
  show("network", wgNetwork());
  printf("%d %d\n", wgBoth(true, 0.5, 200), wgBoth(true, 0.5, 199));
  printf("%lld\n", (long long)wgDivide(8, 2, &error));
  show("error", error);
  wgDivide(8, 0, &error);
  show("error", error);
  wgDivide(8, 0, NULL);
  wgCheck("", &error);
  show("error", error);
  wgCheck(NULL, &error);
  show("error", error);
  edgeNumber(&error);
  show("error", error);
  return 0;
}
