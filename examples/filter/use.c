/* The same library from C. cmd/filter, built as a C archive, holds it:
 *
 *     go build -buildmode=c-archive -o libfilter.a ./cmd/filter
 *     cc -o use use.c libfilter.a
 */
#include <stdio.h>
#include <stdlib.h>

#include "filter/filter.h"

int main(void) {
  printf("%d\n", filterSetNetwork("192.168"));
  printf("%d\n", filterSetNetwork("everywhere"));
  char *network = filterNetwork();
  printf("%s\n", network);
  free(network);
  return 0;
}
